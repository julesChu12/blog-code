package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

var (
	// ErrInvalidCursor indicates a malformed or incomplete pagination token.
	ErrInvalidCursor = errors.New("invalid pagination cursor")
)

// Cursor identifies the exact boundary row of the previous page.
type Cursor struct {
	UpdatedAtMicro int64  `json:"t"`
	ID             uint64 `json:"id"`
}

// Lead represents one CRM lead item returned in list queries.
type Lead struct {
	ID           uint64
	OwnerID      int64
	Status       int8
	CustomerName string
	Phone        string
	UpdatedAt    time.Time
}

// PageResult holds one page of leads and the cursor for the next page.
type PageResult struct {
	Items      []Lead
	HasMore    bool
	NextCursor string
}

// ClampPageSize bounds user-supplied page size to [1, maxPageSize].
func ClampPageSize(size int) int {
	if size <= 0 {
		return defaultPageSize
	}
	if size > maxPageSize {
		return maxPageSize
	}
	return size
}

// EncodeCursor serializes a Cursor into an opaque URL-safe Base64 token.
func EncodeCursor(c Cursor) (string, error) {
	if c.ID == 0 || c.UpdatedAtMicro == 0 {
		return "", ErrInvalidCursor
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return "", fmt.Errorf("marshal cursor: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// DecodeCursor parses and validates an opaque cursor token from the client.
func DecodeCursor(token string) (*Cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, fmt.Errorf("%w: base64 decode failed", ErrInvalidCursor)
	}
	var c Cursor
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("%w: json decode failed", ErrInvalidCursor)
	}
	if c.ID == 0 || c.UpdatedAtMicro == 0 {
		return nil, fmt.Errorf("%w: missing boundary fields", ErrInvalidCursor)
	}
	return &c, nil
}

// BuildLeadsQuery builds a keyset-paginated SQL query requesting limit+1 rows
// so the caller can determine HasMore without running SELECT COUNT(*).
func BuildLeadsQuery(ownerID int64, status int8, cur *Cursor, pageSize int) (string, []any) {
	limit := ClampPageSize(pageSize)
	const baseSelect = `SELECT id, owner_id, status, customer_name, phone, updated_at
FROM crm_leads
WHERE owner_id = ? AND status = ?`

	args := []any{ownerID, status}
	query := baseSelect
	if cur != nil {
		t := time.UnixMicro(cur.UpdatedAtMicro).UTC()
		query += `
  AND (updated_at < ? OR (updated_at = ? AND id < ?))`
		args = append(args, t, t, cur.ID)
	}

	query += `
ORDER BY updated_at DESC, id DESC
LIMIT ?`
	args = append(args, limit+1)
	return query, args
}

// QueryLeads fetches one page from MySQL using keyset pagination.
func QueryLeads(ctx context.Context, db *sql.DB, ownerID int64, status int8, cursorToken string, pageSize int) (*PageResult, error) {
	limit := ClampPageSize(pageSize)
	var cur *Cursor
	if cursorToken != "" {
		decoded, err := DecodeCursor(cursorToken)
		if err != nil {
			return nil, err
		}
		cur = decoded
	}

	query, args := BuildLeadsQuery(ownerID, status, cur, limit)
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query leads: %w", err)
	}
	defer rows.Close()

	items := make([]Lead, 0, limit+1)
	for rows.Next() {
		var l Lead
		if err := rows.Scan(&l.ID, &l.OwnerID, &l.Status, &l.CustomerName, &l.Phone, &l.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan lead: %w", err)
		}
		items = append(items, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate leads: %w", err)
	}

	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}

	var nextCursor string
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		nextCursor, err = EncodeCursor(Cursor{
			UpdatedAtMicro: last.UpdatedAt.UTC().UnixMicro(),
			ID:             last.ID,
		})
		if err != nil {
			return nil, err
		}
	}

	return &PageResult{
		Items:      items,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	}, nil
}
