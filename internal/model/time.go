package model

import (
	"encoding/json"
	"time"
)

// Timestamp — момент времени, который в JSON всегда кодируется как RFC3339
// без долей секунды. Так ответ разбирается и time.RFC3339, и RFC3339Nano.
type Timestamp struct {
	time.Time
}

// MarshalJSON кодирует время строкой RFC3339.
func (t Timestamp) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.Time.Format(time.RFC3339))
}

// UnmarshalJSON разбирает строку RFC3339 или RFC3339Nano.
func (t *Timestamp) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, value)
		if err != nil {
			return err
		}
	}
	t.Time = parsed
	return nil
}
