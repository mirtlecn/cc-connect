package feishu

import (
	"context"
	"sync"
)

// inboundDeliveryOrder serializes only delivery, leaving message preparation
// concurrent. The zero value accepts messages in its first generation.
type inboundDeliveryOrder struct {
	mu               sync.Mutex
	stopped          bool
	generation       context.Context
	cancelGeneration context.CancelFunc
	tails            map[string]*inboundDelivery
	byMessageID      map[string]*inboundDelivery
}

type inboundDelivery struct {
	ctx          context.Context
	cancel       context.CancelFunc
	unwatch      func() bool
	order        *inboundDeliveryOrder
	generation   context.Context
	sessionKey   string
	messageID    string
	previousDone <-chan struct{}
	done         chan struct{}
}

func (o *inboundDeliveryOrder) begin(ctx context.Context, sessionKey, messageID string) *inboundDelivery {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.stopped {
		return nil
	}
	if o.generation == nil {
		o.generation, o.cancelGeneration = context.WithCancel(context.Background())
		o.tails = make(map[string]*inboundDelivery)
		o.byMessageID = make(map[string]*inboundDelivery)
	}
	// The webhook request can end before its event's background work is done.
	prepareCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	delivery := &inboundDelivery{
		ctx:        prepareCtx,
		cancel:     cancel,
		unwatch:    context.AfterFunc(o.generation, cancel),
		order:      o,
		generation: o.generation,
		sessionKey: sessionKey,
		messageID:  messageID,
		done:       make(chan struct{}),
	}
	if previous := o.tails[sessionKey]; previous != nil {
		delivery.previousDone = previous.done
	}
	o.tails[sessionKey] = delivery
	if messageID != "" {
		o.byMessageID[messageID] = delivery
	}
	return delivery
}

// finish completes this slot even when preparation failed or was cancelled.
// A recalled slot still waits for its predecessor to keep the chain intact.
func (d *inboundDelivery) finish(deliver func()) {
	defer d.complete()
	if d.previousDone != nil {
		select {
		case <-d.previousDone:
		case <-d.generation.Done():
			return
		}
	}
	if deliver == nil {
		return
	}
	d.order.mu.Lock()
	canDeliver := d.order.generation == d.generation && d.ctx.Err() == nil
	d.order.mu.Unlock()
	if canDeliver {
		deliver()
	}
}

func (d *inboundDelivery) complete() {
	d.unwatch()
	d.cancel()
	o := d.order
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.tails[d.sessionKey] == d {
		delete(o.tails, d.sessionKey)
	}
	if o.byMessageID[d.messageID] == d {
		delete(o.byMessageID, d.messageID)
	}
	close(d.done)
}

func (o *inboundDeliveryOrder) recall(messageID string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if delivery := o.byMessageID[messageID]; delivery != nil {
		delivery.cancel()
	}
}

func (o *inboundDeliveryOrder) start() { o.reset(false) }
func (o *inboundDeliveryOrder) stop()  { o.reset(true) }

func (o *inboundDeliveryOrder) reset(stopped bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cancelGeneration != nil {
		o.cancelGeneration()
	}
	o.stopped = stopped
	o.generation = nil
	o.cancelGeneration = nil
	o.tails = nil
	o.byMessageID = nil
}
