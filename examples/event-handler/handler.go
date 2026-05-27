// Package main implements a Kafka/NATS event-driven function for kube-fn.
// It demonstrates idempotent event processing, structured logging, and metrics.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Event is the envelope kube-fn wraps around incoming messages.
type Event struct {
	ID        string          `json:"id"`
	Source    string          `json:"source"`
	Type      string          `json:"type"`
	Subject   string          `json:"subject"`
	Time      time.Time       `json:"time"`
	DataCType string          `json:"datacontenttype"`
	Data      json.RawMessage `json:"data"`
}

// OrderCreated is a sample domain event payload.
type OrderCreated struct {
	OrderID    string  `json:"orderId"`
	CustomerID string  `json:"customerId"`
	TotalUSD   float64 `json:"totalUSD"`
	Items      []Item  `json:"items"`
}

// Item represents a line item in an order.
type Item struct {
	SKU      string  `json:"sku"`
	Quantity int     `json:"quantity"`
	Price    float64 `json:"price"`
}

// ProcessResult is what the handler returns.
type ProcessResult struct {
	EventID   string `json:"eventId"`
	Processed bool   `json:"processed"`
	Message   string `json:"message"`
}

var log = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
	Level: slog.LevelInfo,
}))

// Handler is the kube-fn entrypoint for event-driven functions.
// The runtime calls this for each message received from Kafka/NATS.
func Handler(ctx context.Context, event Event) (*ProcessResult, error) {
	log.InfoContext(ctx, "received event",
		"eventId", event.ID,
		"type", event.Type,
		"source", event.Source,
	)

	switch event.Type {
	case "order.created":
		return handleOrderCreated(ctx, event)
	case "order.cancelled":
		return handleOrderCancelled(ctx, event)
	default:
		log.WarnContext(ctx, "unknown event type, skipping",
			"type", event.Type, "eventId", event.ID)
		return &ProcessResult{
			EventID:   event.ID,
			Processed: false,
			Message:   fmt.Sprintf("unknown event type: %s", event.Type),
		}, nil
	}
}

func handleOrderCreated(ctx context.Context, event Event) (*ProcessResult, error) {
	var order OrderCreated
	if err := json.Unmarshal(event.Data, &order); err != nil {
		return nil, fmt.Errorf("parsing order payload: %w", err)
	}

	log.InfoContext(ctx, "processing order",
		"orderId", order.OrderID,
		"customerId", order.CustomerID,
		"total", order.TotalUSD,
		"items", len(order.Items),
	)

	// Idempotency: check if we already processed this event.
	// Real implementation would check a database or Redis.
	if alreadyProcessed(event.ID) {
		log.InfoContext(ctx, "event already processed, skipping", "eventId", event.ID)
		return &ProcessResult{
			EventID:   event.ID,
			Processed: false,
			Message:   "already processed (idempotent skip)",
		}, nil
	}

	// Business logic: send confirmation email, update inventory, etc.
	if err := processOrder(ctx, order); err != nil {
		return nil, fmt.Errorf("processing order %s: %w", order.OrderID, err)
	}

	// Mark as processed
	markProcessed(event.ID)

	log.InfoContext(ctx, "order processed successfully",
		"orderId", order.OrderID,
		"eventId", event.ID,
	)

	return &ProcessResult{
		EventID:   event.ID,
		Processed: true,
		Message:   fmt.Sprintf("order %s processed", order.OrderID),
	}, nil
}

func handleOrderCancelled(ctx context.Context, event Event) (*ProcessResult, error) {
	log.InfoContext(ctx, "order cancellation received", "eventId", event.ID)
	return &ProcessResult{
		EventID:   event.ID,
		Processed: true,
		Message:   "cancellation recorded",
	}, nil
}

func processOrder(ctx context.Context, order OrderCreated) error {
	// Simulate processing time
	time.Sleep(10 * time.Millisecond)
	return nil
}

// In-memory idempotency store — replace with Redis in production
var processed = map[string]bool{}

func alreadyProcessed(id string) bool { return processed[id] }
func markProcessed(id string)         { processed[id] = true }

// main wires up a minimal event loop for local testing.
// In kube-fn, the runtime calls Handler() directly.
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()

	log.Info("event handler starting",
		"function", os.Getenv("FN_FUNCTION_NAME"),
		"namespace", os.Getenv("FN_NAMESPACE"),
	)

	// Simulate receiving an event for local development
	testEvent := Event{
		ID:      "evt-001",
		Type:    "order.created",
		Source:  "order-service",
		Time:    time.Now(),
		Data:    json.RawMessage(`{"orderId":"ord-123","customerId":"cust-456","totalUSD":99.99,"items":[]}`),
	}

	result, err := Handler(ctx, testEvent)
	if err != nil {
		log.Error("handler error", "error", err)
		os.Exit(1)
	}
	data, _ := json.MarshalIndent(result, "", "  ")
	fmt.Println(string(data))
}
