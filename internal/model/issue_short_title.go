package model

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidateIssueShortTitle accepts an optional authored, single-line list name.
func ValidateIssueShortTitle(value string) error {
	if value == "" {
		return nil
	}
	count := utf8.RuneCountInString(value)
	if count > 60 {
		return workspaceInvalid(fmt.Sprintf("short_title limit is 60 characters; got %d", count), "Shorten short_title to at most 60 characters, or clear it.")
	}
	if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) || strings.ContainsAny(value, "\u2028\u2029") {
		return workspaceInvalid("invalid short_title", "Use one line of 1 to 60 characters, or an empty string to clear it.")
	}
	if !strings.ContainsFunc(value, visibleIssueNameRune) {
		return workspaceInvalid("short_title is invisible", "Add visible text, or clear it.")
	}
	return nil
}

// A name needs a visible base character; combining marks and formatting alone
// do not label a row. Keep these characters legal beside visible text.
func visibleIssueNameRune(r rune) bool {
	return unicode.IsGraphic(r) && !unicode.IsSpace(r) && !unicode.IsMark(r) &&
		r != '\u115f' && r != '\u1160' && r != '\u2800' && r != '\u3164' && r != '\uffa0'
}
