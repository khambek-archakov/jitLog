package duration_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/khambek-archakov/jitLog/internal/usecase/training/internal/duration"
)

func TestParse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		text   string
		want   int32
		wantOK bool
	}{
		{name: "plain number", text: "90", want: 90, wantOK: true},
		{name: "surrounding spaces", text: " 45 ", want: 45, wantOK: true},
		{name: "the shortest", text: "1", want: 1, wantOK: true},
		{name: "the longest", text: "600", want: 600, wantOK: true},
		{name: "just past the longest", text: "601"},
		{name: "zero", text: "0"},
		{name: "negative", text: "-5"},
		{name: "doesn't fit int32, must not wrap around", text: "3000000000"},
		{name: "doesn't fit int64 either", text: "99999999999999999999"},
		{name: "not a number", text: "час"},
		{name: "empty (a photo instead of text)", text: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, ok := duration.Parse(tc.text)

			assert.Equal(t, tc.wantOK, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}
