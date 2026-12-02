package main

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestClampPageSize(t *testing.T) {
	cases := []struct {
		name string
		in   int
		want int
	}{
		{name: "negative", in: -10, want: defaultPageSize},
		{name: "zero", in: 0, want: defaultPageSize},
		{name: "min", in: 1, want: 1},
		{name: "normal", in: 20, want: 20},
		{name: "max", in: maxPageSize, want: maxPageSize},
		{name: "overflow", in: 999999, want: maxPageSize},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClampPageSize(tc.in); got != tc.want {
				t.Fatalf("ClampPageSize(%d) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func TestCursorRoundTripAndValidation(t *testing.T) {
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	want := Cursor{UpdatedAtMicro: ts.UnixMicro(), ID: 98765}

	token, err := EncodeCursor(want)
	if err != nil {
		t.Fatalf("EncodeCursor unexpected error: %v", err)
	}
	got, err := DecodeCursor(token)
	if err != nil {
		t.Fatalf("DecodeCursor unexpected error: %v", err)
	}
	if *got != want {
		t.Fatalf("DecodeCursor got %+v, want %+v", *got, want)
	}

	badTokens := []string{"not-base64!!!", "e30", "eyJ0IjoxMjN9"}
	for _, bad := range badTokens {
		if _, err := DecodeCursor(bad); !errors.Is(err, ErrInvalidCursor) {
			t.Fatalf("DecodeCursor(%q) error = %v, want ErrInvalidCursor", bad, err)
		}
	}
}

func TestBuildLeadsQuery(t *testing.T) {
	q1, args1 := BuildLeadsQuery(10086, 2, nil, 0)
	if strings.Contains(q1, "updated_at <") {
		t.Fatalf("first page query must not contain cursor filter: %s", q1)
	}
	if len(args1) != 3 || args1[2] != defaultPageSize+1 {
		t.Fatalf("first page args = %v, want limit+1 (%d)", args1, defaultPageSize+1)
	}

	cur := &Cursor{
		UpdatedAtMicro: time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC).UnixMicro(),
		ID:             500,
	}
	q2, args2 := BuildLeadsQuery(10086, 2, cur, 500)
	if !strings.Contains(q2, "(updated_at < ? OR (updated_at = ? AND id < ?))") {
		t.Fatalf("cursor query missing keyset filter: %s", q2)
	}
	if len(args2) != 6 || args2[5] != maxPageSize+1 {
		t.Fatalf("cursor query args = %v, want clamped limit+1 (%d)", args2, maxPageSize+1)
	}
}
