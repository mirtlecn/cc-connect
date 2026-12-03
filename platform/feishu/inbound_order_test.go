package feishu

import (
	"context"
	"sync"
	"testing"
	"time"
)

func waitForInboundDeliveryTest[T any](t *testing.T, result <-chan T) T {
	t.Helper()
	select {
	case value := <-result:
		return value
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for inbound delivery")
		var zero T
		return zero
	}
}

func requireInboundDeliveryTestBlocked(t *testing.T, delivered <-chan string) {
	t.Helper()
	select {
	case value := <-delivered:
		t.Fatalf("delivered %q before its predecessor", value)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestInboundDeliveryOrder_SerialDeliveryPerSession(t *testing.T) {
	var order inboundDeliveryOrder
	t.Cleanup(order.stop)
	ctx := context.Background()
	first := order.begin(ctx, "topic-a", "first")
	second := order.begin(ctx, "topic-a", "second")
	other := order.begin(ctx, "topic-b", "other")
	arrived := make(chan string, 3)
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseFirst) }) }
	t.Cleanup(release)
	go second.finish(func() { arrived <- "second" })
	go first.finish(func() {
		close(firstStarted)
		<-releaseFirst
		arrived <- "first"
	})
	waitForInboundDeliveryTest(t, firstStarted)
	go other.finish(func() { arrived <- "other" })
	if got := waitForInboundDeliveryTest(t, arrived); got != "other" {
		t.Fatalf("got %q while the first callback was running, want other topic", got)
	}
	requireInboundDeliveryTestBlocked(t, arrived)
	release()
	for _, want := range []string{"first", "second"} {
		if got := waitForInboundDeliveryTest(t, arrived); got != want {
			t.Fatalf("delivered %q, want %q", got, want)
		}
	}
	waitForInboundDeliveryTest(t, second.done)
	waitForInboundDeliveryTest(t, other.done)
	if len(order.tails) != 0 || len(order.byMessageID) != 0 {
		t.Fatal("completed deliveries remain indexed")
	}
}

func TestInboundDeliveryOrder_RecallAndFailurePreserveSequence(t *testing.T) {
	var order inboundDeliveryOrder
	t.Cleanup(order.stop)
	ctx := context.Background()
	first := order.begin(ctx, "topic", "first")
	recalled := order.begin(ctx, "topic", "recall")
	failed := order.begin(ctx, "topic", "failed")
	last := order.begin(ctx, "topic", "last")
	arrived := make(chan string, 3)
	order.recall("recall")
	waitForInboundDeliveryTest(t, recalled.ctx.Done())
	go recalled.finish(func() { arrived <- "recalled" })
	go failed.finish(nil)
	go last.finish(func() { arrived <- "last" })
	requireInboundDeliveryTestBlocked(t, arrived)
	first.finish(func() { arrived <- "first" })
	for _, want := range []string{"first", "last"} {
		if got := waitForInboundDeliveryTest(t, arrived); got != want {
			t.Fatalf("delivered %q, want %q", got, want)
		}
	}
	waitForInboundDeliveryTest(t, last.done)
}

func TestInboundDeliveryOrder_StopCancelsPendingAndIsolatesRestart(t *testing.T) {
	var order inboundDeliveryOrder
	t.Cleanup(order.stop)
	ctx := context.Background()
	first := order.begin(ctx, "topic", "same-id")
	waiting := order.begin(ctx, "topic", "")
	arrived := make(chan string, 3)
	go waiting.finish(func() { arrived <- "old timer" })
	order.stop()
	waitForInboundDeliveryTest(t, first.ctx.Done())
	waitForInboundDeliveryTest(t, waiting.done)
	if order.begin(ctx, "topic", "while-stopped") != nil {
		t.Fatal("registered a delivery after stop")
	}
	order.start()
	current := order.begin(ctx, "topic", "same-id")
	first.finish(func() { arrived <- "old message" })
	order.recall("same-id")
	waitForInboundDeliveryTest(t, current.ctx.Done())
	current.finish(func() { arrived <- "recalled message from new generation" })
	newMessage := order.begin(ctx, "topic", "new")
	newMessage.finish(func() { arrived <- "new" })
	if got := waitForInboundDeliveryTest(t, arrived); got != "new" {
		t.Fatalf("delivered %q, want new generation", got)
	}
}

func TestInboundDeliveryOrder_WebhookCancellationDoesNotCancelPreparation(t *testing.T) {
	type contextKey struct{}
	request, cancel := context.WithCancel(context.WithValue(context.Background(), contextKey{}, "request value"))
	var order inboundDeliveryOrder
	t.Cleanup(order.stop)
	delivery := order.begin(request, "topic", "message")
	cancel()
	if err := delivery.ctx.Err(); err != nil {
		t.Fatalf("request cancellation also cancelled preparation: %v", err)
	}
	if got := delivery.ctx.Value(contextKey{}); got != "request value" {
		t.Fatalf("preparation context value is %v, want request value", got)
	}
	delivered := false
	delivery.finish(func() { delivered = true })
	if !delivered {
		t.Fatal("message did not deliver after the webhook request ended")
	}
}
