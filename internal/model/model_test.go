package model

import (
	"encoding/json"
	"testing"
	"time"
)

func TestCentsRoundTrip(t *testing.T) {
	tests := []struct {
		points float64
		cents  int64
	}{
		{points: 0, cents: 0},
		{points: 500, cents: 50000},
		{points: 500.5, cents: 50050},
		{points: 0.1, cents: 10},
		{points: 0.2, cents: 20},
		{points: 751, cents: 75100},
	}
	for _, tt := range tests {
		if got := Cents(tt.points); got != tt.cents {
			t.Fatalf("Cents(%v) = %d, want %d", tt.points, got, tt.cents)
		}
		if got := FromCents(tt.cents); got != tt.points {
			t.Fatalf("FromCents(%d) = %v, want %v", tt.cents, got, tt.points)
		}
	}
}

func TestPublicOrderHidesEmptyAccrual(t *testing.T) {
	value := 0.0
	positive := 500.5
	hidden := PublicOrder(Order{Status: StatusProcessed, Accrual: &value})
	if hidden.Accrual != nil {
		t.Fatal("zero accrual must be omitted")
	}
	processing := PublicOrder(Order{Status: StatusProcessing, Accrual: &positive})
	if processing.Accrual != nil {
		t.Fatal("processing accrual must be omitted")
	}
	shown := PublicOrder(Order{Status: StatusProcessed, Accrual: &positive})
	if shown.Accrual == nil || *shown.Accrual != positive {
		t.Fatalf("accrual = %v, want %v", shown.Accrual, positive)
	}
}

func TestTimestampJSONIsRFC3339(t *testing.T) {
	moment := time.Date(2020, 12, 10, 15, 15, 45, 123000000, time.FixedZone("MSK", 3*60*60))
	raw, err := json.Marshal(Timestamp{Time: moment})
	if err != nil {
		t.Fatal(err)
	}
	const want = `"2020-12-10T15:15:45+03:00"`
	if string(raw) != want {
		t.Fatalf("json = %s, want %s", raw, want)
	}

	var parsed Timestamp
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if !parsed.Equal(moment.Truncate(time.Second)) {
		t.Fatalf("parsed = %s", parsed)
	}
	if err := json.Unmarshal([]byte(`123`), &parsed); err == nil {
		t.Fatal("expected error for non-string timestamp")
	}
	if err := json.Unmarshal([]byte(`"not-a-time"`), &parsed); err == nil {
		t.Fatal("expected error for invalid timestamp")
	}
}
