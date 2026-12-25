package chain

import (
	"strings"

	"github.com/khambek-archakov/jitLog/internal/usecase/dto"
)

// abandons reports whether in means the user has left the dialog they had
// open: they sent /start, or tapped a button that isn't one of the
// dialog's own (ownPrefixes). The dialog's draft is dropped then and the
// input goes on to whatever it was actually meant for — otherwise a
// half-finished dialog would swallow every other button in the bot, or
// quietly take some later message as its answer.
func abandons(in dto.Input, ownPrefixes ...string) bool {
	if in.IsStartCmd {
		return true
	}

	if !in.HasCallback {
		return false
	}

	for _, p := range ownPrefixes {
		if strings.HasPrefix(in.CallbackData, p) {
			return false
		}
	}

	return true
}
