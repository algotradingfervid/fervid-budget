//go:build !race

package store

// mail5RaceEnabled is set under -race, where wall-clock bounds are skipped.
const mail5RaceEnabled = false
