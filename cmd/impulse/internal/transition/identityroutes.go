package transition

import (
	"regexp"
	"slices"
	"strings"
)

// appRoutesFile is a browser project's routes, relative to its source root.
const appRoutesFile = "app/app.routes.ts"

// appMenusFile is a browser project's menu file, relative to its source root: the menus
// the library's frame draws, which place the pages the routes carry.
const appMenusFile = "app/app.menus.ts"

// The library's calls a browser application asks for the pages of an auth's generated
// management through. Among the routes: identityRoutes, spread, for the people's pages,
// then tenantsRoute and tenantSignInRoute, elements, for the tenants page and the tenant's
// Sign-in settings. Among a menu group's entries in the menu file: identityMenuPages,
// spread, then tenantsPage, inviteTenantAction and tenantSignInPage, elements, for the
// tenants page, the invitation of a tenant and the tenant's Sign-in settings. Each refuses
// an API description that does not carry the auth.
const (
	identityRoutesCall     = "identityRoutes"
	tenantsRouteCall       = "tenantsRoute"
	tenantSignInRouteCall  = "tenantSignInRoute"
	identityMenuPagesCall  = "identityMenuPages"
	tenantsPageCall        = "tenantsPage"
	inviteTenantActionCall = "inviteTenantAction"
	tenantSignInPageCall   = "tenantSignInPage"
)

// identityPagesCalls are the seven calls, in the order a list of them is written or
// reported.
var identityPagesCalls = []string{
	identityRoutesCall, tenantsRouteCall, tenantSignInRouteCall,
	identityMenuPagesCall, tenantsPageCall, inviteTenantActionCall, tenantSignInPageCall,
}

// pagesFile is a file of a browser project that asks for the pages of an auth's
// management, by its path under the project's source root, and the call it spreads.
type pagesFile struct {
	file, call string
}

// pagesFiles are the routes and the menu file.
var pagesFiles = []pagesFile{{appRoutesFile, identityRoutesCall}, {appMenusFile, identityMenuPagesCall}}

// tsWordRE finds the identifiers of a run of TypeScript.
var tsWordRE = regexp.MustCompile(`[A-Za-z_$][A-Za-z0-9_$]*`)

// tsImportRE finds a named import, on one line or over several.
var tsImportRE = regexp.MustCompile(`(?m)^import\s*\{([^}]*)\}\s*from\s*'[^']*';\n`)

// identityDrop is what dropIdentityRoutes did to one file: the calls it took out and the
// calls it left where they stand, each named once in the order of identityPagesCalls, and
// whether a menu group or a menu the removal left empty went with them.
type identityDrop struct {
	taken, left []string
	emptied     bool
}

// emptiedClause is what a sentence that reports the drop adds when a group or a menu went.
func (d identityDrop) emptiedClause() string {
	if !d.emptied {
		return ""
	}

	return ", and the groups and menus that were left empty"
}

// callsNamed names the calls as a sentence names them: a spread as the identityRoutes
// spreads, any other call by its name, joined by commas.
func callsNamed(calls []string) string {
	named := make([]string, 0, len(calls))
	for _, call := range calls {
		if call == identityRoutesCall || call == identityMenuPagesCall {
			call = "the " + call + " spreads"
		}
		named = append(named, call)
	}

	return strings.Join(named, ", ")
}

// identityCallRE finds a call of the seven: its name and the parenthesis that opens its
// arguments, with the ... of a spread where it is there.
var identityCallRE = regexp.MustCompile(`(?:\.\.\.)?(` + strings.Join(identityPagesCalls, "|") + `)\(`)

// dropIdentityRoutes returns a routes file or a menu file without the pages of an auth's
// generated management, and what it did. A browser application whose site's program
// generates no management is described no such pages, and names nothing of them. Each of
// the seven calls goes where it starts its line and nothing but a comma follows it on the
// line it ends on, with the lines a formatter laid it over and the comment lines over it;
// and where it is the only element of an array on one line, which is left []. Any other
// is left where it stands, for a person, and the search goes on past it; a name on a
// comment line is no call. Then what the calls alone used goes: the names of an import
// (the import when they were its only names) and a constant declared at the top of the
// file. Then what the removal left empty, until nothing more is: an array is written [],
// and a menu group with no entry goes, then a menu with no group, with the comment lines
// over them; the frame would draw neither. A file nothing was taken out of comes back as
// it was.
func dropIdentityRoutes(text string) (edited string, drop identityDrop) {
	original := text
	taken, left := map[string]bool{}, map[string]bool{}
	var removed []string
	for from := 0; ; {
		m := identityCallRE.FindStringSubmatchIndex(text[from:])
		if m == nil {
			break
		}
		at, nameAt, open := from+m[0], from+m[2], from+m[1]-1
		name := text[nameAt:open]
		if nameAt > 0 && isTSWordByte(text[nameAt-1]) {
			from = nameAt + 1

			continue
		}
		line := strings.LastIndexByte(text[:at], '\n') + 1
		before := strings.TrimSpace(text[line:at])
		if strings.HasPrefix(before, "//") || strings.HasPrefix(before, "*") || strings.HasPrefix(before, "/*") {
			from = open + 1

			continue
		}
		start, end, ok := identityCallSpan(text, line, at, open)
		if !ok {
			left[name] = true
			from = open + 1

			continue
		}
		removed = append(removed, text[start:end])
		text = text[:start] + text[end:]
		taken[name] = true
		from = start
	}
	drop.taken, drop.left = inCallOrder(taken), inCallOrder(left)
	if len(drop.taken) == 0 {
		return original, drop
	}
	// What the removed text named, until nothing removed names anything more. A call that
	// was left still uses its name, which dropUnusedName does not count as a use where the
	// ... of a spread stands before it.
	for len(removed) > 0 {
		words := tsWordRE.FindAllString(removed[0], -1)
		removed = removed[1:]
		for _, word := range words {
			if left[word] {
				continue
			}
			var more string
			text, more = dropUnusedName(text, word)
			if more != "" {
				removed = append(removed, more)
			}
		}
	}
	// What the removal left empty, in rounds: an emptied group's going can empty its
	// menu's groups.
	for {
		next, went := dropEmptied(text)
		if next == text {
			break
		}
		text, drop.emptied = next, drop.emptied || went
	}
	// A removed import or constant leaves no blank line doubled, and none at the top.
	for strings.Contains(text, "\n\n\n") {
		text = strings.ReplaceAll(text, "\n\n\n", "\n\n")
	}

	return strings.TrimLeft(text, "\n"), drop
}

// identityCallSpan returns what goes of the call that occurs at at (the start of its
// line at line, its arguments opening at open): its whole lines, with the comment lines
// over them, where it starts its line and nothing but a comma follows it on the line it
// ends on; the call's text alone where it is the only element of an array on one line.
// Not ok where it is neither, which leaves it where it stands.
func identityCallSpan(text string, line, at, open int) (start, end int, ok bool) {
	end, ok = tsClose(text, open)
	if !ok {
		return 0, 0, false
	}
	end = tsChained(text, end)
	if at > 0 && text[at-1] == '[' && end < len(text) && text[end] == ']' {
		return at, end, true
	}
	if strings.TrimSpace(text[line:at]) != "" {
		return 0, 0, false
	}
	lineEnd := len(text)
	if newline := strings.IndexByte(text[end:], '\n'); newline >= 0 {
		lineEnd = end + newline + 1
	}
	if rest := strings.TrimSpace(text[end:lineEnd]); rest != "" && rest != "," {
		return 0, 0, false
	}

	return tsCommentAbove(text, line), lineEnd, true
}

// isTSWordByte reports whether b can be part of a TypeScript identifier.
func isTSWordByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// inCallOrder lists the calls of a set in the order of identityPagesCalls.
func inCallOrder(set map[string]bool) []string {
	var calls []string
	for _, call := range identityPagesCalls {
		if set[call] {
			calls = append(calls, call)
		}
	}

	return calls
}

// The lines dropEmptied reads an emptied array and object by: the ] that closes an array
// on the line after the one it opens on, and the { of an object opened alone on its line.
// What the removal left empty is read by lines and indentation, never by matching brackets
// across lines: the menu file's comments hold apostrophes, which tsClose reads as the start
// of a string.
var (
	emptyCloseRE = regexp.MustCompile(`^\s*\]([,;]?)$`)
	objectOpenRE = regexp.MustCompile(`^(\s*)\{$`)
)

// A menu group's entries and a menu's groups once the removal emptied them, as their own
// lines, and a group with no entry as the only element of its array on one line.
const (
	noEntriesLine  = "entries: [],"
	noGroupsLine   = "groups: [],"
	oneLineNoGroup = "[{ entries: [] }]"
)

// dropEmptied makes one round over what the removal left empty: an array whose [ ends a
// line and whose ] starts the next is written [], a group with no entry goes (over several
// lines, or on one line as the only element of its array), and a menu with no group goes,
// each object with the comment lines over it. A group with a label of its own, and an
// object with any other property, stays. Reports whether a group or a menu went.
func dropEmptied(text string) (edited string, went bool) {
	lines := strings.Split(text, "\n")
	for i := 0; i+1 < len(lines); i++ {
		if m := emptyCloseRE.FindStringSubmatch(lines[i+1]); m != nil && strings.HasSuffix(lines[i], "[") {
			lines[i] += "]" + m[1]
			lines = slices.Delete(lines, i+1, i+2)
		}
	}
	text = strings.Join(lines, "\n")
	if strings.Contains(text, oneLineNoGroup) {
		text, went = strings.ReplaceAll(text, oneLineNoGroup, "[]"), true
	}
	lines = strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		end, ok := emptyObject(lines, i)
		if !ok {
			continue
		}
		start := i
		for start > 0 && strings.HasPrefix(strings.TrimSpace(lines[start-1]), "//") {
			start--
		}
		lines = slices.Delete(lines, start, end+1)
		went = true
		i = start - 1
	}

	return strings.Join(lines, "\n"), went
}

// emptyObject reports whether the object that opens alone on line i is a menu group with
// no entry or a menu with no group: between its { and the }, at the same indentation,
// comment lines and either one entries: [] line, or one label line and one groups: []
// line. Returns the line of its }.
func emptyObject(lines []string, i int) (end int, ok bool) {
	m := objectOpenRE.FindStringSubmatch(lines[i])
	if m == nil {
		return 0, false
	}
	entries, labels, groups := 0, 0, 0
	for end = i + 1; end < len(lines); end++ {
		switch body := strings.TrimSpace(lines[end]); {
		case strings.HasPrefix(body, "//"):
		case body == noEntriesLine:
			entries++
		case body == noGroupsLine:
			groups++
		case strings.HasPrefix(body, "label:"):
			labels++
		default:
			if lines[end] != m[1]+"}," {
				return 0, false
			}
			group := entries == 1 && labels == 0 && groups == 0
			menu := entries == 0 && labels == 1 && groups == 1

			return end, group || menu
		}
	}

	return 0, false
}

// tsStatement returns the lines of the element that starts at the line of at and whose
// first parenthesis opens at open: through the matching parenthesis, the calls chained on
// it, and the end of that line, with the comment lines directly over it.
func tsStatement(text string, at, open int) (start, end int, ok bool) {
	start = strings.LastIndexByte(text[:at], '\n') + 1
	if strings.TrimSpace(text[start:at]) != "" {
		return 0, 0, false
	}
	end, ok = tsClose(text, open)
	if !ok {
		return 0, 0, false
	}
	end = tsChained(text, end)
	if newline := strings.IndexByte(text[end:], '\n'); newline >= 0 {
		end += newline + 1
	} else {
		end = len(text)
	}

	return tsCommentAbove(text, start), end, true
}

// tsChained returns the offset after the calls chained on the result that ends at end:
// .map(underTenant).
func tsChained(text string, end int) int {
	for end < len(text) && text[end] == '.' {
		next := strings.IndexByte(text[end:], '(')
		if next < 0 || strings.ContainsAny(text[end:end+next], "\n,;") {
			break
		}
		closed, ok := tsClose(text, end+next)
		if !ok {
			break
		}
		end = closed
	}

	return end
}

// tsClose returns the offset after the bracket matching the one at open, reading past
// the brackets nested in it and the string literals.
func tsClose(text string, open int) (int, bool) {
	depth := 0
	for i := open; i < len(text); i++ {
		switch text[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		case '\'', '"', '`':
			closed := strings.IndexByte(text[i+1:], text[i])
			if closed < 0 {
				return 0, false
			}
			i += closed + 1
		}
	}

	return 0, false
}

// tsCommentAbove returns where the run of comment lines directly over the line starting
// at start begins, or start when there is none.
func tsCommentAbove(text string, start int) int {
	for start > 0 {
		prev := strings.LastIndexByte(text[:start-1], '\n') + 1
		if !strings.HasPrefix(strings.TrimSpace(text[prev:start]), "//") {
			break
		}
		start = prev
	}

	return start
}

// dropUnusedName removes the declaration of a name nothing in the file uses any longer:
// its place in a named import, or the constant it names at the top of the file. Returns
// the file and the text of a removed constant, which may have been the only use of
// other names.
func dropUnusedName(text, name string) (edited, removed string) {
	word := regexp.MustCompile(`(^|[^A-Za-z0-9_$.])` + regexp.QuoteMeta(name) + `($|[^A-Za-z0-9_$])`)
	uses := word.FindAllStringSubmatchIndex(text, -1)
	if len(uses) != 1 {
		return text, ""
	}
	at := uses[0][3] // where the name starts, after what stands before it
	// A name of an import.
	for _, m := range tsImportRE.FindAllStringSubmatchIndex(text, -1) {
		if at < m[2] || at >= m[3] {
			continue
		}
		var kept []string
		for _, part := range strings.Split(text[m[2]:m[3]], ",") {
			part = strings.TrimSpace(part)
			local := part
			if _, alias, ok := strings.Cut(part, " as "); ok {
				local = strings.TrimSpace(alias)
			}
			if part != "" && local != name {
				kept = append(kept, part)
			}
		}
		if len(kept) == 0 {
			return text[:m[0]] + text[m[1]:], ""
		}

		return text[:m[2]] + " " + strings.Join(kept, ", ") + " " + text[m[3]:], ""
	}
	// A constant declared at the top of the file.
	start := strings.LastIndexByte(text[:at], '\n') + 1
	if !strings.HasPrefix(text[start:], "const "+name+" ") {
		return text, ""
	}
	end := tsStatementEnd(text, start)
	if end < 0 {
		return text, ""
	}
	start = tsCommentAbove(text, start)
	// The blank line that set the declaration apart goes with it.
	if strings.HasPrefix(text[end:], "\n") && (start == 0 || strings.HasSuffix(text[:start], "\n\n")) {
		end++
	}

	return text[:start] + text[end:], text[start:end]
}

// tsStatementEnd returns the offset after the line that ends the statement starting at
// start: the first semicolon outside every bracket and string. -1 when there is none.
func tsStatementEnd(text string, start int) int {
	depth := 0
	for i := start; i < len(text); i++ {
		switch text[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '\'', '"', '`':
			closed := strings.IndexByte(text[i+1:], text[i])
			if closed < 0 {
				return -1
			}
			i += closed + 1
		case ';':
			if depth == 0 {
				if newline := strings.IndexByte(text[i:], '\n'); newline >= 0 {
					return i + newline + 1
				}

				return len(text)
			}
		}
	}

	return -1
}
