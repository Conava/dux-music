package ipc

import (
	"errors"
	"fmt"

	"github.com/duxlabs-dev/dux-music/core/internal/source"
)

// What an add does with tracks the playlist already has; without a choice the
// whole add is refused.
const (
	DuplicatesAdd  = "add"
	DuplicatesSkip = "skip"
	DuplicatesDesc = "add|skip: what to do with tracks the playlist already has; default: refuse the add"
)

// CheckDuplicates says whether an add has to look at what the playlist holds.
// A removal taken back restores what was there, copies and all.
func CheckDuplicates(choice, reason string) (bool, error) {
	switch choice {
	case DuplicatesAdd:
		return false, nil
	case "", DuplicatesSkip:
		return reason != EditUndo, nil
	}
	return false, errors.New(`duplicates must be "add" or "skip"`)
}

// Unheld is the part of add to send to a playlist that holds held: all of it
// when nothing is there yet, the rest with DuplicatesSkip, else a refusal.
func Unheld[T any, K comparable](add []T, key func(T) K, held []K, choice string) ([]T, error) {
	has := make(map[K]bool, len(held))
	for _, k := range held {
		has[k] = true
	}
	var rest []T
	for _, t := range add {
		if !has[key(t)] {
			rest = append(rest, t)
		}
	}
	n := len(add) - len(rest)
	if n == 0 || choice == DuplicatesSkip {
		return rest, nil
	}
	what := "the track is"
	if len(add) > 1 {
		what = fmt.Sprintf("%d of %d tracks are", n, len(add))
	}
	return nil, source.CodeError{Code: "duplicates", Message: what + " already in the playlist; use duplicates=add or duplicates=skip"}
}
