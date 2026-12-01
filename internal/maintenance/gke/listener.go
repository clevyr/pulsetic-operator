package gke

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"cloud.google.com/go/pubsub/v2"
	pulseticv1 "github.com/clevyr/pulsetic-operator/api/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

// ErrInvalidSubscription is returned when the subscription is not a full subscription name.
var ErrInvalidSubscription = errors.New("subscription must be projects/<project>/subscriptions/<name>")

var errReceiveStopped = errors.New("receive stopped without an error")

// UpgradeListener receives GKE cluster notifications from Pub/Sub and opens a maintenance window on every Account
// while a node pool upgrades.
type UpgradeListener struct {
	Client client.Client

	// Subscription is the full subscription name, projects/<project>/subscriptions/<name>.
	Subscription string
	// MaxDuration caps the maintenance window if the upgrade completion is never received.
	MaxDuration time.Duration
	// GracePeriod keeps the maintenance window open after the upgrade completes.
	GracePeriod time.Duration
}

// NeedLeaderElection ensures only the leader acts on notifications.
func (l *UpgradeListener) NeedLeaderElection() bool {
	return true
}

func (l *UpgradeListener) Start(ctx context.Context) error {
	logger := log.FromContext(ctx).WithName("gke-upgrade-listener")

	project, ok := subscriptionProject(l.Subscription)
	if !ok {
		return fmt.Errorf("%w: %q", ErrInvalidSubscription, l.Subscription)
	}

	backoff := wait.Backoff{Duration: 5 * time.Second, Factor: 2, Jitter: 0.1, Steps: 8, Cap: 5 * time.Minute}
	for {
		err := l.receive(ctx, project)
		select {
		case <-ctx.Done():
			return nil
		default:
			logger.Error(err, "GKE upgrade listener stopped, retrying", "subscription", l.Subscription)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff.Step()):
		}
	}
}

func (l *UpgradeListener) receive(ctx context.Context, project string) error {
	logger := log.FromContext(ctx).WithName("gke-upgrade-listener")

	c, err := pubsub.NewClient(ctx, project)
	if err != nil {
		return fmt.Errorf("pubsub.NewClient: %w", err)
	}
	defer func() {
		_ = c.Close()
	}()

	logger.Info("Listening for GKE upgrade notifications", "subscription", l.Subscription)
	err = c.Subscriber(l.Subscription).Receive(ctx, func(ctx context.Context, m *pubsub.Message) {
		if err := l.handle(ctx, m.Attributes, time.Now()); err != nil {
			logger.Error(err, "Failed to handle GKE notification", "id", m.ID)
			m.Nack()
			return
		}
		m.Ack()
	})
	if err == nil {
		err = errReceiveStopped
	}
	return fmt.Errorf("receive: %w", err)
}

func (l *UpgradeListener) handle(ctx context.Context, attributes map[string]string, now time.Time) error {
	act, p, err := classify(attributes)
	if err != nil || act == actionNone {
		return err
	}

	list := &pulseticv1.AccountList{}
	if err := l.Client.List(ctx, list); err != nil {
		return fmt.Errorf("list accounts: %w", err)
	}

	logger := log.FromContext(ctx).WithName("gke-upgrade-listener")
	for _, item := range list.Items {
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			account := &pulseticv1.Account{}
			if err := l.Client.Get(ctx, client.ObjectKeyFromObject(&item), account); err != nil {
				return err
			}

			var window *pulseticv1.MaintenanceWindow
			var changed bool
			switch act {
			case actionStart:
				window, changed = startWindow(
					account.Status.Maintenance, p.Operation, reason(attributes, p), now, l.MaxDuration,
				)
			case actionEnd:
				window, changed = endWindow(account.Status.Maintenance, p.Operation, p.EndTime, now, l.GracePeriod)
			}
			if !changed {
				return nil
			}

			account.Status.Maintenance = window
			if err := l.Client.Status().Update(ctx, account); err != nil {
				return err
			}
			if window != nil {
				logger.Info("Updated maintenance window", "account", account.Name,
					"reason", window.Reason, "until", window.Until.Time)
			} else {
				logger.Info("Ended maintenance window", "account", account.Name)
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("update account %q: %w", item.Name, err)
		}
	}
	return nil
}

func subscriptionProject(name string) (string, bool) {
	parts := strings.Split(name, "/")
	if len(parts) != 4 || parts[0] != "projects" || parts[2] != "subscriptions" || parts[1] == "" || parts[3] == "" {
		return "", false
	}
	return parts[1], true
}
