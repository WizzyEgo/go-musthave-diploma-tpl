package luhn

import "testing"

func TestValid(t *testing.T) {
	tests := []struct {
		number string
		want   bool
	}{
		{number: "", want: false},
		{number: "0", want: true},
		{number: "1", want: false},
		{number: "79927398713", want: true},
		{number: "79927398714", want: false},
		{number: "12345678903", want: true},
		{number: "2377225624", want: true},
		{number: "12a3", want: false},
		{number: "123 456", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.number, func(t *testing.T) {
			if got := Valid(tt.number); got != tt.want {
				t.Fatalf("Valid(%q) = %v, want %v", tt.number, got, tt.want)
			}
		})
	}
}
