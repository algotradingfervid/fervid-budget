package store

import "strings"

// searchWords splits a search into the words each of which must match some
// searchable field (F6): rows print "Growth / Travel", so typing that finds
// the rows on project Growth and head Travel. Words are separated by
// whitespace and a lone "/" is not a word. A search with one word is that
// word, exactly as before; one of nothing but slashes is its trimmed text.
func searchWords(q string) []string {
	text := strings.TrimSpace(q)
	if text == "" {
		return nil
	}
	var words []string
	for _, w := range strings.Fields(text) {
		if w != "/" {
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		return []string{text}
	}
	return words
}
