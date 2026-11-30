package utils

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

var (
	errNilTransaction = errors.New("cannot enqueue outbox event on nil transaction")
	errEmptyEventType  = errors.New("outbox event type must not be empty")
)

// EnqueueOutboxEventTx writes an event to outbox_events table within a database transaction (Transactional Outbox Pattern).
func EnqueueOutboxEventTx(ctx context.Context, tx pgx.Tx, shopID string, eventType string, payload interface{}) error {
	if tx == nil {
		return errNilTransaction
	}

	cleanType := strings.TrimSpace(eventType)
	if cleanType == "" {
		return errEmptyEventType
	}

	var payloadBytes []byte
	var err error

	// Fast pass-through for pre-marshaled JSON payloads
	switch p := payload.(type) {
	case []byte:
		payloadBytes = p
	case json.RawMessage:
		payloadBytes = []byte(p)
	case string:
		payloadBytes = []byte(p)
	default:
		payloadBytes, err = json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("failed to marshal outbox event payload: %w", err)
		}
	}

	query := `
		INSERT INTO outbox_events (shop_id, event_type, payload, status, created_at)
		VALUES ($1, $2, $3, 'pending', NOW())
	`
	_, err = tx.Exec(ctx, query, strings.TrimSpace(shopID), cleanType, payloadBytes)
	return err
}
