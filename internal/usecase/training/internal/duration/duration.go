// Package duration parses a training's length — shared by every training
// scenario that takes one from the user (create's DurationStep, update's
// duration edit), so they all agree on what's valid.
package duration

import (
	"strconv"
	"strings"
)

// Max is the longest training that can be logged, in minutes. Ten hours
// comfortably covers a full-day seminar; anything longer is a typo.
const Max = 600

// NotParsedText is the reply to a duration Parse rejects.
const NotParsedText = "Не смог разобрать длительность, напиши минуты цифрами — от 1 до 600."

// Parse reads a whole number of minutes in [1, Max].
func Parse(text string) (int32, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(text), 10, 32)
	if err != nil || n < 1 || n > Max {
		return 0, false
	}

	return int32(n), true
}
