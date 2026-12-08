// Package words holds the rules the library spells a code name by: its words in a sentence a
// person reads, and the plural a record's table and resource are named by.
package words

import (
	"regexp"
	"strings"

	"github.com/ettle/strcase"
)

// InWords spells a code name as words in lower case: "HangarPasses" is "hangar passes",
// "dueDate" is "due date", "WingID" is "wing id". A plural acronym, capital letters and
// the s that ends them, is one word and keeps its letters as written: "crewIDs" is "crew
// IDs", where splitting it at its last capital made "crew i ds". It is the one place the
// library turns a name into words a person reads.
func InWords(name string) string {
	var parts []string
	start := 0
	for i := 0; i < len(name); i++ {
		end, ok := pluralAcronymAt(name, i)
		if !ok {
			continue
		}
		parts = append(parts, lowerWords(name[start:i]), name[i:end])
		start = end
		i = end - 1
	}
	if parts == nil {
		return lowerWords(name)
	}
	parts = append(parts, lowerWords(name[start:]))

	kept := parts[:0]
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			kept = append(kept, part)
		}
	}

	return strings.Join(kept, " ")
}

// RoleInWords names a role as a sentence a person reads names it, and as a role picker
// shows it: its words in lower case with the first in upper case, so "NightShiftLead" is
// "Night shift lead". A plural acronym keeps its letters: "KeyIDs" is "Key IDs". An empty
// name stays empty. It is the one place the library's Go code spells a role; the stored
// name stays in a refusal's cause, for the server's log.
func RoleInWords(role string) string {
	spelled := InWords(role)
	if spelled == "" {
		return spelled
	}

	return strings.ToUpper(spelled[:1]) + spelled[1:]
}

// The opening letters of a word written with a vowel and said with a consonant ("a user",
// "a one-time code"), of a word written with an h nobody says ("an hour"), and the letters
// whose names open with a vowel sound, for a word said letter by letter ("an HQ unit", "a
// URL"): articleFor's, in the browser package.
var (
	saidWithConsonant  = regexp.MustCompile(`^(uni([^nm]|$)|us[aeu]|uti|ute|eu|one|once)`)
	saidWithVowel      = regexp.MustCompile(`^(hour|honest|honor|heir)`)
	saidLetterByLetter = regexp.MustCompile(`^[A-Z]{2,}$`)
)

const (
	lettersSaidWithVowel = "AEFHILMNORSX"
	articleA             = "a"
	articleAn            = "an"
)

// WithArticle is the word with "a" or "an" before it, as a sentence names one of them, by
// how the word is said aloud: "a sector", "an office", "a unit", "an hour", and a first
// word in capitals letter by letter ("an HQ unit", "a URL"). It is the rule the browser
// package picks an article by (articleFor), so a sentence the server writes and one a page
// writes agree.
func WithArticle(word string) string {
	return article(word) + " " + word
}

// article is "a" or "an" for the word that follows, read off its first word.
func article(word string) string {
	first := ""
	if fields := strings.Fields(word); len(fields) > 0 {
		first = fields[0]
	}
	if saidLetterByLetter.MatchString(first) {
		if strings.ContainsRune(lettersSaidWithVowel, rune(first[0])) {
			return articleAn
		}

		return articleA
	}
	lower := strings.ToLower(first)
	switch {
	case saidWithVowel.MatchString(lower):
		return articleAn
	case saidWithConsonant.MatchString(lower):
		return articleA
	case lower != "" && strings.ContainsRune("aeiou", rune(lower[0])):
		return articleAn
	default:
		return articleA
	}
}

// Plural is the name of a record's table and resource: the override where one is given for
// the name, otherwise the English suffix rules. A consonant and y become ies, a vowel and z
// double the z (Quizzes), a sibilant ending (s, x, z, ch, sh) takes es, and everything else
// takes s. It reads the map and writes nothing, so it is safe to call from concurrent
// generation phases.
func Plural(name string, overrides map[string]string) string {
	if plural, ok := overrides[name]; ok {
		return plural
	}

	toLower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(toLower, "y") && len(toLower) > 1 && !isVowel(toLower[len(toLower)-2]):
		return name[:len(name)-1] + "ies"
	case strings.HasSuffix(toLower, "z") && len(toLower) > 1 && isVowel(toLower[len(toLower)-2]):
		return name + "zes"
	case strings.HasSuffix(toLower, "s"), strings.HasSuffix(toLower, "x"), strings.HasSuffix(toLower, "z"),
		strings.HasSuffix(toLower, "ch"), strings.HasSuffix(toLower, "sh"):
		return name + "es"
	default:
		return name + "s"
	}
}

// isVowel reports a lower-case vowel, for the plural rules.
func isVowel(b byte) bool {
	switch b {
	case 'a', 'e', 'i', 'o', 'u':
		return true
	default:
		return false
	}
}

// pluralAcronymAt reports whether a plural acronym starts at name[i], and where it ends:
// a run, as long as it goes, of two or more ASCII capital letters, followed at once by a
// lower-case s that ends the name or is followed by anything but an ASCII lower-case
// letter.
func pluralAcronymAt(name string, i int) (end int, ok bool) {
	if i > 0 && isUpper(name[i-1]) {
		return 0, false
	}
	j := i
	for j < len(name) && isUpper(name[j]) {
		j++
	}
	if j-i < 2 || j >= len(name) || name[j] != 's' {
		return 0, false
	}
	if j+1 < len(name) && isLower(name[j+1]) {
		return 0, false
	}

	return j + 1, true
}

// lowerWords spells a name that holds no plural acronym: its words in lower case, cut
// where its case or its separators change.
func lowerWords(name string) string {
	return strcase.ToCase(name, strcase.LowerCase, ' ')
}

// isUpper reports whether c is an ASCII capital letter.
func isUpper(c byte) bool {
	return 'A' <= c && c <= 'Z'
}

// isLower reports whether c is an ASCII lower-case letter.
func isLower(c byte) bool {
	return 'a' <= c && c <= 'z'
}
