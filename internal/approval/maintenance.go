package approval

import (
	"context"
	"errors"
	"log"
	"time"
)

const maintenanceInterval = time.Second
const commandRetention = 15 * time.Minute

// Backoff bounds of a card update that failed for a temporary reason.
const (
	firstCardRetry = 500 * time.Millisecond
	maxCardRetry   = time.Minute
)

// cardRetry delays the next update of one card. It applies to one snapshot, so a new
// state is always tried at once.
type cardRetry struct {
	snapshot cardSnapshot
	delay    time.Duration
	at       time.Time
}

// cardSnapshot is the part of a request that decides what its card shows.
type cardSnapshot struct {
	state          string
	delivery       string
	commandVisible bool
}

// snapshotOf returns the card snapshot of record.
func snapshotOf(record Record) cardSnapshot {
	return cardSnapshot{record.State, record.Delivery, record.Action.Command != ""}
}

// waitingCard returns a placeholder that cannot authorize anything if posting
// succeeds without a usable API response.
func waitingCard() Card {
	return Card{Text: notificationText, Blocks: []any{
		map[string]any{"type": "section", "text": plainText("Approval controls are being prepared. Use the original app if they do not appear.")},
	}}
}

// wakeMaintenance requests a pass after a change. SQLite also retains outstanding work.
func (broker *Broker) wakeMaintenance() {
	select {
	case broker.wake <- struct{}{}:
	default:
	}
}

// maintain recovers abandoned requests and synchronizes card snapshots in order.
func (broker *Broker) maintain(ctx context.Context) {
	ticker := time.NewTicker(maintenanceInterval)
	defer ticker.Stop()
	var retryAt time.Time
	for ctx.Err() == nil {
		broker.reconcile(ctx)
		if !broker.now().Before(retryAt) {
			retryAt = broker.syncCards(ctx)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		case <-broker.wake:
		}
	}
}

// reconcile resolves incomplete receipts with no live hook and scrubs retained commands.
func (broker *Broker) reconcile(ctx context.Context) {
	ids, err := broker.store.Unfinished(ctx)
	if err != nil {
		log.Printf("approvals: cannot list unfinished requests: %v", err)
		return
	}
	for _, id := range ids {
		if broker.liveDecision(id) != nil {
			continue
		}
		if broker.retryReceipt(ctx, id) {
			continue
		}
		if err := broker.store.RecoverOrphan(ctx, id); err != nil {
			log.Printf("approvals: cannot recover request %s: %v", id, err)
		}
	}
	if err := broker.store.ForgetClosedCommands(ctx, broker.now().Add(-commandRetention)); err != nil {
		log.Printf("approvals: cannot clear retained commands: %v", err)
	}
}

// retryReceipt preserves a known local handoff result across temporary write failures.
func (broker *Broker) retryReceipt(ctx context.Context, id string) bool {
	broker.mutex.Lock()
	delivery, found := broker.receipts[id]
	broker.mutex.Unlock()
	if !found {
		return false
	}
	if broker.recordDelivery(ctx, id, delivery) {
		broker.mutex.Lock()
		delete(broker.receipts, id)
		broker.mutex.Unlock()
	}
	return true
}

// syncCards publishes unsynchronized snapshots and returns Slack's next retry time.
func (broker *Broker) syncCards(ctx context.Context) time.Time {
	records, err := broker.store.CardsToSync(ctx)
	if err != nil {
		log.Printf("approvals: cannot list cards to update: %v", err)
		return time.Time{}
	}
	for _, record := range records {
		if ctx.Err() != nil {
			break
		}
		if record.State == StatePending && (broker.liveDecision(record.ID) == nil || !broker.now().Before(record.DeadlineAt)) {
			continue
		}
		retry := broker.retries[record.ID]
		if retry.snapshot == snapshotOf(record) && broker.now().Before(retry.at) {
			continue
		}
		err := broker.syncCard(ctx, record)
		var limited *RateLimitError
		if errors.As(err, &limited) {
			return broker.now().Add(limited.RetryAfter)
		}
		if err != nil {
			log.Printf("approvals: cannot update card %s: %v", record.ID, err)
			broker.delayCard(record)
			continue
		}
		delete(broker.retries, record.ID)
	}
	return time.Time{}
}

// delayCard doubles the wait before the next try of the same card snapshot.
func (broker *Broker) delayCard(record Record) {
	retry := broker.retries[record.ID]
	delay := firstCardRetry
	if retry.snapshot == snapshotOf(record) {
		delay = min(retry.delay*2, maxCardRetry)
	}
	broker.retries[record.ID] = cardRetry{snapshotOf(record), delay, broker.now().Add(delay)}
}

// syncCard records which snapshot reached Slack so concurrent changes stay queued. A
// snapshot that Slack refuses for good counts as handled, so it is not sent again.
func (broker *Broker) syncCard(ctx context.Context, record Record) error {
	if err := broker.slack.UpdateCard(ctx, record.SlackChannel, record.SlackTS, RenderCard(record, broker.machine)); err != nil {
		if !permanentUpdateFailure(err) {
			return err
		}
		log.Printf("approvals: giving up on card %s in state %s: %v", record.ID, record.State, err)
	}
	return broker.store.CardSynced(ctx, record)
}
