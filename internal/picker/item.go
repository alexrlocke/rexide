// Package picker implements the picker's data model. Sources list items,
// sessions rank the items for a query, and the results are rendered as rows of
// styled text. The package does no drawing and does not depend on Rex.
package picker

import (
	"encoding/json"
	"path/filepath"
)

// The kinds of item. An adapter uses the kind to decide what to do with an
// item.
const (
	KindFile  = "file"
	KindMatch = "match"
	KindRange = "range"
	KindItem  = "item"
)

// Item is one thing to pick.
type Item struct {
	// Text is what the query matches. It is also what the list shows, unless
	// Label is set.
	Text string `json:"text"`
	// Kind is one of the Kind constants.
	Kind string `json:"kind"`
	// Path is the item's file. It is absolute, or relative to the picker's
	// root.
	Path    string `json:"path,omitempty"`
	Line    int    `json:"line,omitempty"`
	EndLine int    `json:"end_line,omitempty"`
	Col     int    `json:"col,omitempty"`
	// Label is shown instead of Text if it is set.
	Label string `json:"label,omitempty"`
	// Mark is a short status to draw before the item, such as "M" from git.
	Mark string `json:"mark,omitempty"`
	// Detail is dimmed text to draw after the item.
	Detail string `json:"detail,omitempty"`
	// Preview is the text to preview for an item that is not a file.
	Preview string `json:"preview,omitempty"`
	// Data is a value from a custom source. It is passed back unchanged.
	Data json.RawMessage `json:"data,omitempty"`
}

// Abs returns the item's absolute path, or "" if it has no path. Relative
// paths are joined to root.
func (it Item) Abs(root string) string {
	if it.Path == "" {
		return ""
	}
	if filepath.IsAbs(it.Path) {
		return filepath.Clean(it.Path)
	}
	return filepath.Join(root, it.Path)
}

// Span is a run of text in one style.
//
// The block maps style names to colours. The names are "match", "dir", "file",
// "dim", "line", "col", "mark", "icon", "added", "modified", "deleted" and
// "untracked". If Fg is set, it overrides the colour of the style. Fg is either
// a hex colour, such as "#ff0000", or the number of a colour in the terminal's
// palette, from "0" to "255".
type Span struct {
	Text  string `json:"t"`
	Style string `json:"s,omitempty"`
	Fg    string `json:"fg,omitempty"`
	Bold  bool   `json:"b,omitempty"`
}
