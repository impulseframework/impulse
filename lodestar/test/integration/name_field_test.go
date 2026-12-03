package integration

// The name a list shows beside an id that points to a row with one, read by the server
// with each page of rows, sorted and filtered by: the console's list columns on an id
// draw it (ships.config.ts and the other pages).
//
// Demonstrates: column.name-field.

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"github.com/go-playground/errors/v5"
	"github.com/impulseframework/impulse"
	"github.com/impulseframework/impulse/accesstypes"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/crewhandlers"
	"github.com/impulseframework/impulse/lodestar/pkg/identity/membershandlers"
	"github.com/impulseframework/impulse/resource"
	"github.com/impulseframework/impulse/resource/live"
)

// TestNameField_passesByLevel pins a list sorted by, and showing, the name of the row an
// id points to. The marshal reads Anvil's hangar passes with each pass's level by name:
// every pass carries the name beside its level's key, one name a key, and the list
// sorted by the name walks two rows a page in the order of the names, the key breaking
// ties, the same rows forward and back. Passes of one level are equal names the cursor
// has to cross.
func TestNameField_passesByLevel(t *testing.T) {
	t.Parallel()

	_, h, _ := sharedWorld(t)

	// The passes as they stand, with the name each carries. Other tests add passes to
	// the shared world, so every walk below is held to these by their ids.
	type pass struct {
		id   string
		name string
	}
	var passes []pass
	rr := doRequestRecordedAs(t, h, "marshal", http.MethodGet, sectorPath(anvil, "hangar-passes?columns=id,levelId,levelName&sort=id&limit=200"), "")
	assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())
	levels := make(map[string]string)
	alike := make(map[string]int)
	tie := 0
	for _, row := range decodeRows(t, rr.Body.Bytes()) {
		p := pass{id: cell[string](t, row, "id"), name: cell[string](t, row, "levelName")}
		level := cell[string](t, row, "levelId")
		if p.name == "" {
			t.Errorf("pass %s of level %s carries an empty name", p.id, level)
		}
		if known, ok := levels[level]; ok && known != p.name {
			t.Errorf("level %s is named %q and %q", level, known, p.name)
		}
		levels[level] = p.name
		alike[p.name]++
		tie = max(tie, alike[p.name])
		passes = append(passes, p)
	}
	if len(alike) < 2 || tie < 3 {
		t.Fatalf("the seeded passes carry %d level names over %d passes, %d at most alike; the walk needs two names and three passes alike", len(alike), len(passes), tie)
	}

	ids := make([]string, 0, len(passes))
	for _, p := range passes {
		ids = append(ids, p.id)
	}
	held := url.QueryEscape("id:in:(" + strings.Join(ids, ",") + ")")

	for _, direction := range []string{"asc", "desc"} {
		t.Run(direction, func(t *testing.T) {
			t.Parallel()

			// The key always ascends, whichever way the names run.
			sorted := slices.Clone(passes)
			slices.SortFunc(sorted, func(a, b pass) int {
				byName := cmp.Compare(a.name, b.name)
				if direction == "desc" {
					byName = -byName
				}

				return cmp.Or(byName, cmp.Compare(a.id, b.id))
			})
			want := make([]string, 0, len(sorted))
			for _, p := range sorted {
				want = append(want, p.id)
			}

			target := sectorPath(anvil, fmt.Sprintf("hangar-passes?columns=id,levelName&sort=levelName:%s&limit=2&filter=%s", direction, held))
			forward, backward, pages := walkBothWays(t, h, "marshal", target, projectedKeys("id", []string{"id", "levelName"}))
			if !slices.Equal(forward, want) {
				t.Errorf("forward walk = %v, want %v", forward, want)
			}
			if !slices.Equal(backward, want) {
				t.Errorf("backward walk = %v, want %v", backward, want)
			}
			if wantPages := (len(want) + 1) / 2; pages != wantPages {
				t.Errorf("pages = %d, want %d of two rows", pages, wantPages)
			}
		})
	}
}

// TestNameField_fixedValueNames pins that a column of fixed values sorts by what it
// shows: Anvil's missions sorted by their status's name come in the order of the
// names, not of the keys the rows store, each row carrying the name beside its key.
func TestNameField_fixedValueNames(t *testing.T) {
	t.Parallel()

	_, h, _ := sharedWorld(t)

	for _, direction := range []string{"asc", "desc"} {
		t.Run(direction, func(t *testing.T) {
			t.Parallel()

			rr := doRequestRecordedAs(t, h, "marshal", http.MethodGet, sectorPath(anvil, "missions?columns=id,statusId,statusName&sort=statusName:"+direction+"&limit=100"), "")
			assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())
			rows := decodeRows(t, rr.Body.Bytes())
			var names []string
			keys := make(map[string]string)
			for _, row := range rows {
				name := cell[string](t, row, "statusName")
				if key := cell[string](t, row, "statusId"); keys[key] == "" {
					keys[key] = name
				} else if keys[key] != name {
					t.Errorf("status %s is named %q and %q", key, keys[key], name)
				}
				names = append(names, name)
			}
			if len(keys) < 2 {
				t.Fatalf("the missions show %d statuses over %d rows; the order needs two", len(keys), len(rows))
			}
			inOrder := slices.IsSorted(names)
			if direction == "desc" {
				inOrder = slices.IsSortedFunc(names, func(a, b string) int { return cmp.Compare(b, a) })
			}
			if !inOrder {
				t.Errorf("missions sorted by statusName %s came with the names %v", direction, names)
			}
		})
	}
}

// namedRow is one row of a list as the name tests read it: the row's id, the id it holds
// of the row it points to, and the name the list shows beside that id, empty where the
// row shows none.
type namedRow struct {
	id   string
	key  string
	name string
}

// namedRows reads a list as the person, each row's id, the id field and the name field
// beside it; a row that leaves either out reads it as empty.
func namedRows(t *testing.T, h http.Handler, user accesstypes.User, target, idField, nameField string) []namedRow {
	t.Helper()

	var rows []namedRow
	for _, row := range listRows(t, h, user, target) {
		r := namedRow{id: cell[string](t, row, "id")}
		r.key, _ = row[idField].(string)
		r.name, _ = row[nameField].(string)
		rows = append(rows, r)
	}

	return rows
}

// heldTo is the filter that holds a list to the rows read first: other tests add passes
// to the shared world, so every check below is held to these by their ids.
func heldTo(rows []namedRow) string {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.id)
	}

	return "id:in:(" + strings.Join(ids, ",") + ")"
}

// byName is the order of a list sorted by a name: by the name, a row that shows none
// first ascending and last descending, where the database puts NULL, and the key
// ascending among equal names, whichever way the names run.
func byName(rows []namedRow, direction string) []string {
	sorted := slices.Clone(rows)
	slices.SortFunc(sorted, func(a, b namedRow) int {
		order := cmp.Compare(a.name, b.name)
		if direction == "desc" {
			order = -order
		}

		return cmp.Or(order, cmp.Compare(a.id, b.id))
	})
	ids := make([]string, 0, len(sorted))
	for _, r := range sorted {
		ids = append(ids, r.id)
	}

	return ids
}

// idsBesideName reads the ids of a page whose rows carry the id and the name field and
// nothing else, a row that shows no name leaving the name out.
func idsBesideName(nameField string) func(t *testing.T, body []byte) []string {
	return func(t *testing.T, body []byte) []string {
		t.Helper()

		var ids []string
		for _, row := range decodeRows(t, body) {
			for column := range row {
				if column != "id" && column != nameField {
					t.Errorf("row carries %s beside id and %s: %v", column, nameField, row)
				}
			}
			ids = append(ids, cell[string](t, row, "id"))
		}

		return ids
	}
}

// walkByName walks a sector's list sorted by the name field two rows a page, forward and
// back, held to the rows given, and holds each walk to the order byName gives.
func walkByName(t *testing.T, h http.Handler, user accesstypes.User, sector, list, nameField string, rows []namedRow) {
	t.Helper()

	for _, direction := range []string{"asc", "desc"} {
		t.Run(nameField+" "+direction, func(t *testing.T) {
			t.Parallel()

			want := byName(rows, direction)
			target := sectorPath(sector, fmt.Sprintf("%s?columns=id,%s&sort=%s:%s&limit=2&filter=%s", list, nameField, nameField, direction, url.QueryEscape(heldTo(rows))))
			forward, backward, pages := walkBothWays(t, h, user, target, idsBesideName(nameField))
			if !slices.Equal(forward, want) {
				t.Errorf("forward walk = %v, want %v", forward, want)
			}
			if !slices.Equal(backward, want) {
				t.Errorf("backward walk = %v, want %v", backward, want)
			}
			if wantPages := (len(want) + 1) / 2; pages != wantPages {
				t.Errorf("pages = %d, want %d of two rows", pages, wantPages)
			}
		})
	}
}

// filteredIDs is the ids of one of Anvil's lists under a filter, as the marshal reads
// it, held to the rows given, sorted. The filter is posted in the request's body, as the
// browser library sends one that reaches personal data.
func filteredIDs(t *testing.T, h http.Handler, list, filter string, rows []namedRow) []string {
	t.Helper()

	status, body := doRequestAs(t, h, "marshal", http.MethodPost, sectorPath(anvil, list+"?columns=id&limit=200"), postedFilter(t, heldTo(rows)+","+filter))
	assertStatus(t, status, http.StatusOK, body)

	return idsOf(t, decodeRows(t, body))
}

// idsWhere is the ids of the rows that hold, sorted.
func idsWhere(rows []namedRow, holds func(namedRow) bool) []string {
	var ids []string
	for _, r := range rows {
		if holds(r) {
			ids = append(ids, r.id)
		}
	}
	slices.Sort(ids)

	return ids
}

// namesByID reads a list's rows as the person, the name of each by its id.
func namesByID(t *testing.T, h http.Handler, user accesstypes.User, target, name string) map[string]string {
	t.Helper()

	names := make(map[string]string)
	for _, row := range listRows(t, h, user, target) {
		names[cell[string](t, row, "id")] = cell[string](t, row, name)
	}

	return names
}

// TestNameField_passesBySquadron pins a list shown, sorted and filtered by the name of a
// row of another table. The marshal reads Anvil's hangar passes with each pass's
// squadron by name: every pass that names a squadron carries the name the squadrons'
// list gives it, and a pass that names none carries no name; the list sorted by the name
// walks two rows a page in the order of the names, two passes of Tongs crossing the
// cursor and the passes that name no squadron together where the database puts NULL;
// the squadrons' names answer contains, through the squadrons' search index; and the
// filter by the id, and a squadron's own list of its passes, give what they gave before.
func TestNameField_passesBySquadron(t *testing.T) {
	t.Parallel()

	_, h, _ := sharedWorld(t)

	squadrons := namesByID(t, h, "marshal", sectorPath(anvil, "squadrons?columns=id,name&limit=200"), "name")
	passes := namedRows(t, h, "marshal", sectorPath(anvil, "hangar-passes?columns=id,squadronId,squadronName&sort=id&limit=200"), "squadronId", "squadronName")
	perSquadron := make(map[string]int)
	unnamed := 0
	for _, p := range passes {
		if p.key == "" {
			if p.name != "" {
				t.Errorf("pass %s names no squadron and shows the name %q", p.id, p.name)
			}
			unnamed++

			continue
		}
		if want := squadrons[p.key]; p.name != want {
			t.Errorf("pass %s of squadron %s shows %q, want %q, the squadron's name", p.id, p.key, p.name, want)
		}
		perSquadron[p.key]++
	}
	if len(perSquadron) < 2 || perSquadron[squadronTongsID] < 2 || unnamed == 0 {
		t.Fatalf("the seeded passes name %d squadrons, %d passes of Tongs and %d of no squadron; the walk needs two squadrons, two passes of one and one of none", len(perSquadron), perSquadron[squadronTongsID], unnamed)
	}

	walkByName(t, h, "marshal", anvil, "hangar-passes", "squadronName", passes)

	t.Run("contains, through the squadrons' search index", func(t *testing.T) {
		t.Parallel()

		const part = "ong"
		want := idsWhere(passes, func(p namedRow) bool { return strings.Contains(strings.ToLower(p.name), part) })
		if len(want) == 0 || len(want) == len(passes) {
			t.Fatalf("%q is in the names of %d of %d passes; the filter needs some in and some out", part, len(want), len(passes))
		}
		if got := filteredIDs(t, h, "hangar-passes", "squadronName:contains:"+part, passes); !slices.Equal(got, want) {
			t.Errorf("squadronName:contains:%s = %v, want %v", part, got, want)
		}
	})
	t.Run("the filter by the id, and a squadron's own list of its passes", func(t *testing.T) {
		t.Parallel()

		want := idsWhere(passes, func(p namedRow) bool { return p.key == squadronTongsID })
		for _, filter := range []string{"squadronId:in:(" + squadronTongsID + ")", "squadronId:eq:" + squadronTongsID} {
			if got := filteredIDs(t, h, "hangar-passes", filter, passes); !slices.Equal(got, want) {
				t.Errorf("%s = %v, want %v", filter, got, want)
			}
		}
	})
}

// passValue is the value of a pass on Anvil's dock, at the visit level, held by the
// field given.
func passValue(holder, id string) string {
	return fmt.Sprintf(`{"hangarId":%q,%q:%q,"levelId":"visit"}`, hangarAnvilDockID, holder, id)
}

// createPassAs writes a pass in Anvil as the person, through the route the console's
// form uses, and answers its id.
func createPassAs(t *testing.T, h http.Handler, user accesstypes.User, value string) string {
	t.Helper()

	status, body := doRequestAs(t, h, user, http.MethodPatch, consoleAPI+"/resources",
		fmt.Sprintf(`[{"op":"add","path":%q,"value":%s}]`, opPath(anvil, "hangar-passes"), value))
	assertStatus(t, status, http.StatusOK, body)
	ids, _ := decodeRow(t, body)["hangarPasses"].([]any)
	if len(ids) != 1 {
		t.Fatalf("created ids = %v, want one pass id: %s", ids, body)
	}
	id, _ := ids[0].(string)

	return id
}

// TestNameField_passesByPersonAndGroup pins the names of a pass's holder read from two
// views, the sector's people (CrewSectorUsers, known by DisplayName) and the sector's
// groups (CrewSectorGroups, known by Name). In a world of its own the marshal writes a
// pass for a person of Anvil who has no name and one for each of Anvil's two groups:
// every pass shows its person's name as the sector's people list gives it, the nameless
// person's being the username, and its group's name as the sector's groups list gives
// it; the list sorts by each name both ways; and each name filters by the whole name
// beside the ids. A person's name is personal data, since it is the username of a person
// with no name: the list filtered by it in the URL is refused.
func TestNameField_passesByPersonAndGroup(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	w := newIdentityWorld(t)
	username := "nameless-" + identitySuffix()
	nameless := makeCrewAccount(ctx, t, w.db, accesstypes.User(username))
	if err := w.engine.UserManager().AddUserRoles(ctx, accesstypes.DomainPolicyScope(anvil), nameless, "Armorer"); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(%s, Armorer, Anvil) error = %v", username, err)
	}
	groups := namesByID(t, w.h, "marshal", sectorPath(anvil, sectorGroupsPath+"?columns=id,name&limit=200"), "name")
	if len(groups) < 2 {
		t.Fatalf("Anvil keeps %d groups; the walk needs two", len(groups))
	}
	createPassAs(t, w.h, "marshal", passValue("userId", string(nameless)))
	for id := range groups {
		createPassAs(t, w.h, "marshal", passValue("groupId", id))
	}

	people := namesByID(t, w.h, "marshal", sectorPath(anvil, "crew-sector-users?columns=id,displayName&limit=200"), "displayName")
	if got := people[string(nameless)]; got != username {
		t.Errorf("the sector's people list the nameless person as %q, want the username %q", got, username)
	}
	for _, tt := range []struct {
		idField, nameField string
		names              map[string]string
		accepted           []string
		personal           bool // a filter by the name is refused in the URL
	}{
		{idField: "userId", nameField: "userName", names: people, accepted: []string{username}, personal: true},
		{idField: "groupId", nameField: "groupName", names: groups},
	} {
		passes := namedRows(t, w.h, "marshal", sectorPath(anvil, "hangar-passes?columns=id,"+tt.idField+","+tt.nameField+"&sort=id&limit=200"), tt.idField, tt.nameField)
		held := make(map[string]int)
		for _, p := range passes {
			if want := tt.names[p.key]; p.name != want {
				t.Errorf("pass %s holding %s %q shows %s %q, want %q", p.id, tt.idField, p.key, tt.nameField, p.name, want)
			}
			if p.name != "" {
				held[p.name]++
			}
		}
		for _, name := range tt.accepted {
			if held[name] == 0 {
				t.Errorf("no pass shows %s %q", tt.nameField, name)
			}
		}
		if len(held) < 2 {
			t.Fatalf("the passes show %d names of %s; the walk needs two", len(held), tt.nameField)
		}

		walkByName(t, w.h, "marshal", anvil, "hangar-passes", tt.nameField, passes)

		for name := range held {
			want := idsWhere(passes, func(p namedRow) bool { return p.name == name })
			filter := fmt.Sprintf("%s:eq:%q", tt.nameField, name)
			if got := filteredIDs(t, w.h, "hangar-passes", filter, passes); !slices.Equal(got, want) {
				t.Errorf("%s = %v, want %v", filter, got, want)
			}
		}
		if !tt.personal {
			continue
		}
		byName := heldTo(passes) + "," + fmt.Sprintf("%s:eq:%q", tt.nameField, username)
		status, body := doRequestAs(t, w.h, "marshal", http.MethodGet, sectorPath(anvil, "hangar-passes?columns=id&limit=200&filter="+url.QueryEscape(byName)), "")
		assertStatus(t, status, http.StatusBadRequest, body)
		if want := "cannot filter on sensitive field in URL: " + tt.nameField; !strings.Contains(string(body), want) {
			t.Errorf("the refusal = %s, want it to say %q", body, want)
		}
	}
}

// TestNameField_sortiesByPilot pins a sortie's pilot by name, read from the sector's
// people (CrewSectorUsers, known by DisplayName). The marshal reads Anvil's sorties with
// each pilot's name beside the id, and every sortie shows the name the marshal's list of
// Anvil's people gives that id; the flight lead, who lists the people's names, reads the
// same sorties with the same names; the quartermaster, who lists the sorties' pilots and
// none of the people, reads the ids and no name, and is refused the name when the
// request asks for it.
func TestNameField_sortiesByPilot(t *testing.T) {
	t.Parallel()

	w := newIdentityWorld(t)
	people := namesByID(t, w.h, "marshal", sectorPath(anvil, "crew-sector-users?columns=id,displayName&limit=200"), "displayName")
	target := sectorPath(anvil, "sorties?columns=id,pilotUserId,pilotUserName&limit=100")

	sorties := namedRows(t, w.h, "marshal", target, "pilotUserId", "pilotUserName")
	if len(sorties) < 2 {
		t.Fatalf("Anvil holds %d sorties; the checks need two", len(sorties))
	}
	shown := make(map[string]string, len(sorties))
	names := make(map[string]bool)
	for _, s := range sorties {
		if want := people[s.key]; s.name != want {
			t.Errorf("sortie %s flown by %q shows pilotUserName %q, want %q", s.id, s.key, s.name, want)
		}
		shown[s.id] = s.name
		if s.name != "" {
			names[s.name] = true
		}
	}
	if len(names) < 2 {
		t.Fatalf("Anvil's sorties show %d pilots' names; the checks need two", len(names))
	}

	byLead := namedRows(t, w.h, "lead", target, "pilotUserId", "pilotUserName")
	if len(byLead) != len(sorties) {
		t.Fatalf("the flight lead reads %d sorties, want the marshal's %d", len(byLead), len(sorties))
	}
	for _, s := range byLead {
		if want, ok := shown[s.id]; !ok || s.name != want {
			t.Errorf("the flight lead reads sortie %s with pilotUserName %q, want the marshal's %q", s.id, s.name, want)
		}
	}

	for _, row := range listRows(t, w.h, "quartermaster", sectorPath(anvil, "sorties?limit=100")) {
		if _, ok := row["pilotUserId"]; !ok {
			t.Errorf("the quartermaster reads sortie %v with no pilotUserId", row["id"])
		}
		if name, ok := row["pilotUserName"]; ok {
			t.Errorf("the quartermaster reads sortie %v with pilotUserName %v, which they may not list", row["id"], name)
		}
	}
	status, body := doRequestAs(t, w.h, "quartermaster", http.MethodGet, target, "")
	assertStatus(t, status, http.StatusForbidden, body)
}

// TestNameField_aSquadronOfAnotherSector pins that a name is read in the request's own
// tenant: a pass of Anvil that names a squadron of Bastion, written straight into the
// table since the foreign key holds no sector and nothing refuses it, shows its
// squadron's id and no name to Anvil's marshal, and matches squadronName:isnull with the
// passes that name no squadron.
func TestNameField_aSquadronOfAnotherSector(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	w := newIdentityWorld(t)
	stray := impulse.Must(impulse.NewUUID()).String()
	if _, err := w.db.Apply(ctx, []*spanner.Mutation{spanner.InsertMap("HangarPasses", map[string]any{
		"Id": stray, "SectorId": anvil, "HangarId": hangarAnvilDockID, "SquadronId": squadronPortcullisID, "LevelId": "visit",
	})}); err != nil {
		t.Fatalf("writing a pass of Anvil for Portcullis: %v", err)
	}

	passes := namedRows(t, w.h, "marshal", sectorPath(anvil, "hangar-passes?columns=id,squadronId,squadronName&sort=id&limit=200"), "squadronId", "squadronName")
	i := slices.IndexFunc(passes, func(p namedRow) bool { return p.id == stray })
	if i < 0 {
		t.Fatalf("Anvil's passes %v hold no pass %s", passes, stray)
	}
	if got := passes[i]; got.key != squadronPortcullisID || got.name != "" {
		t.Errorf("the pass for Portcullis shows squadronId %q and squadronName %q, want %s and no name", got.key, got.name, squadronPortcullisID)
	}
	want := idsWhere(passes, func(p namedRow) bool { return p.name == "" })
	if got := filteredIDs(t, w.h, "hangar-passes", "squadronName:isnull", passes); !slices.Equal(got, want) || !slices.Contains(got, stray) {
		t.Errorf("squadronName:isnull = %v, want %v, the pass for Portcullis among them", got, want)
	}
}

// namesHeader reads the lists an answer says its request registered for its names
// (live.NamesHeader); nil where it names none.
func namesHeader(t *testing.T, header http.Header) *live.Names {
	t.Helper()

	value := header.Get(live.NamesHeader)
	if value == "" {
		return nil
	}
	decoded, err := url.PathUnescape(value)
	if err != nil {
		t.Fatalf("url.PathUnescape(%s) error = %v", live.NamesHeader, err)
	}
	var names live.Names
	if err := json.Unmarshal([]byte(decoded), &names); err != nil {
		t.Fatalf("json.Unmarshal(%s) error = %v", live.NamesHeader, err)
	}

	return &names
}

// TestNameField_aRenameTellsTheTab pins that an open list is told when a name it shows
// changes. The marshal's tab holds Anvil's passes by the squadron's name, and the
// governor's Bastion's: each answer names the squadrons' list of its own sector as the
// list the names are read from, and once a squadron of Anvil is renamed the marshal's
// change set carries Anvil's list of squadrons and the governor's carries none. A tab
// that holds the passes by the person's name registers the sector's people, and a person
// renamed reaches it: the users table belongs to no sector, so the people lists of every
// sector are told.
func TestNameField_aRenameTellsTheTab(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	fake := live.NewFake()
	w := newIdentityWorldWithLive(t, fake)
	subscribe := func(user accesstypes.User, tab, sector, columns string) *live.Names {
		t.Helper()

		rr := doRequestRecordedWithHeaders(t, w.h, user, http.MethodGet, versioned(sectorPath(sector, "hangar-passes"), liveSeed)+"&columns="+columns, "", liveHeaders(tab))
		assertStatus(t, rr.Code, http.StatusOK, rr.Body.Bytes())

		return namesHeader(t, rr.Header())
	}
	squadronsOf := func(sector string) *live.Names {
		return &live.Names{
			Of:    live.SubscriptionRequest{Resource: "HangarPasses", Domain: sector},
			Names: []live.SubscriptionRequest{{Resource: "Squadrons", Domain: sector, NameField: "name"}},
		}
	}
	for _, tt := range []struct {
		user        accesstypes.User
		tab, sector string
	}{{user: "marshal", tab: liveTabAnvil, sector: anvil}, {user: "governor", tab: liveTabBastion, sector: bastion}} {
		if got, want := subscribe(tt.user, tt.tab, tt.sector, "id,squadronName"), squadronsOf(tt.sector); !namesEqual(got, want) {
			t.Errorf("%s's answer names %+v, want %+v", tt.user, got, want)
		}
	}

	status, body := doRequestAs(t, w.h, "marshal", http.MethodPatch, consoleAPI+"/resources",
		fmt.Sprintf(`[{"op":"patch","path":%q,"value":{"name":"Hammer Two"}}]`, opPath(anvil, "squadrons/"+squadronHammerID)))
	assertStatus(t, status, http.StatusOK, body)
	if got := changeNames(fake.Changes(principalID("marshal"))); !slices.Contains(got, "list|Squadrons||"+anvil+"|false") {
		t.Errorf("the marshal's change set = %v, want Anvil's list of squadrons in it", got)
	}
	for _, change := range changeNames(fake.Changes(principalID("governor"))) {
		if strings.Contains(change, "|Squadrons|") {
			t.Errorf("the governor's change set holds %s: Bastion's tab is told of a squadron of Anvil", change)
		}
	}

	// The person holds a role at Anvil, and one for the whole application beside it, so no
	// sector manages the account and the governor names it.
	person := w.seedCrewUser(ctx, t, "renamed-"+identitySuffix())
	if err := w.engine.UserManager().AddUserRoles(ctx, accesstypes.DomainPolicyScope(anvil), accesstypes.User(person.String()), "Armorer"); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(Armorer, Anvil) error = %v", err)
	}
	if err := w.engine.UserManager().AddUserRoles(ctx, accesstypes.GlobalPolicyScope(), accesstypes.User(person.String()), "CrewCommon"); err != nil {
		t.Fatalf("access.UserManager.AddUserRoles(CrewCommon, the whole application) error = %v", err)
	}
	want := &live.Names{
		Of:    live.SubscriptionRequest{Resource: "HangarPasses", Domain: anvil},
		Names: []live.SubscriptionRequest{{Resource: "CrewSectorUsers", Domain: anvil, NameField: "displayName"}},
	}
	if got := subscribe("marshal", "tab-anvil-people", anvil, "id,userName"); !namesEqual(got, want) {
		t.Errorf("the marshal's answer by the person's name names %+v, want %+v", got, want)
	}
	status, body = doRequestAs(t, w.h, "governor", http.MethodPost, consoleAPI+"/set-crew-user-name", fmt.Sprintf(`{"userId":%q,"name":"Renamed Rhea"}`, person))
	assertStatus(t, status, http.StatusNoContent, body)
	if got := changeNames(fake.Changes(principalID("marshal"))); !slices.Contains(got, "resource|CrewSectorUsers|||false") {
		t.Errorf("the marshal's change set = %v, want the sector's people in it", got)
	}
}

// namesEqual reports whether two answers name the same lists.
func namesEqual(got, want *live.Names) bool {
	if got == nil || want == nil {
		return got == want
	}

	return got.Of == want.Of && slices.Equal(got.Names, want.Names)
}

// TestNameField_rostersAndAssignments pins the two views over the squadron memberships
// that joined names of their own and now carry the ids alone: the squadron rosters and
// the pilot assignments of Anvil, as the marshal reads them, show each squadron's name
// as the squadrons' list gives it and each pilot's as the pilots' list gives it, the
// values the views joined; each sorts by the name; and the squadron's name filters.
func TestNameField_rostersAndAssignments(t *testing.T) {
	t.Parallel()

	_, h, _ := sharedWorld(t)

	squadrons := namesByID(t, h, "marshal", sectorPath(anvil, "squadrons?columns=id,name&limit=200"), "name")
	pilots := namesByID(t, h, "marshal", consoleAPI+"/pilots?columns=id,displayName&limit=all", "displayName")
	for _, tt := range []struct {
		list    string
		columns string
		names   map[string]map[string]string // the name field: the id field beside it and the names it reads
	}{
		{list: "squadron-rosters", columns: "squadronId,userId,squadronName,pilotId,pilotName", names: map[string]map[string]string{"squadronName": nil, "pilotName": pilots}},
		{list: "pilot-assignments", columns: "squadronId,userId,squadronName,wingName", names: map[string]map[string]string{"squadronName": squadrons}},
	} {
		rows := listRows(t, h, "marshal", sectorPath(anvil, tt.list+"?columns="+tt.columns+"&limit=200"))
		if len(rows) < 2 {
			t.Fatalf("%s holds %d rows of Anvil; the checks need two", tt.list, len(rows))
		}
		for nameField, names := range tt.names {
			if names == nil {
				// The roster's squadron name is its own column, joined as before.
				names = squadrons
			}
			idField := strings.TrimSuffix(nameField, "Name") + "Id"
			for _, row := range rows {
				id, _ := row[idField].(string)
				name, _ := row[nameField].(string)
				if want := names[id]; name != want {
					t.Errorf("%s row %v shows %s %q, want %q", tt.list, row, nameField, name, want)
				}
			}
			for _, direction := range []string{"asc", "desc"} {
				sorted := listRows(t, h, "marshal", sectorPath(anvil, tt.list+"?columns="+tt.columns+"&limit=200&sort="+nameField+":"+direction))
				var shown []string
				for _, row := range sorted {
					name, _ := row[nameField].(string)
					shown = append(shown, name)
				}
				inOrder := slices.IsSorted(shown)
				if direction == "desc" {
					inOrder = slices.IsSortedFunc(shown, func(a, b string) int { return cmp.Compare(b, a) })
				}
				if !inOrder || len(sorted) != len(rows) {
					t.Errorf("%s sorted by %s %s came with the names %v over %d rows, want them in order over %d", tt.list, nameField, direction, shown, len(sorted), len(rows))
				}
			}
		}
		filtered := listRows(t, h, "marshal", sectorPath(anvil, tt.list+"?columns="+tt.columns+"&limit=200&filter="+url.QueryEscape(`squadronName:eq:"Tongs"`)))
		want := 0
		for _, row := range rows {
			if row["squadronId"] == squadronTongsID {
				want++
			}
		}
		if len(filtered) != want || want == 0 {
			t.Errorf("%s filtered by squadronName Tongs gives %d rows, want %d, Tongs' own", tt.list, len(filtered), want)
		}
		for _, row := range filtered {
			if row["squadronId"] != squadronTongsID {
				t.Errorf("%s filtered by squadronName Tongs gives %v", tt.list, row)
			}
		}
	}

	// The roster's pilot name is a filter key by itself: the roster's PilotId is indexed,
	// and so is the pilots' DisplayName.
	rosters := listRows(t, h, "marshal", sectorPath(anvil, "squadron-rosters?columns=squadronId,userId,pilotId,pilotName&limit=200"))
	var pilot string
	for _, row := range rosters {
		if name, _ := row["pilotName"].(string); name != "" {
			pilot = name

			break
		}
	}
	want := 0
	for _, row := range rosters {
		if row["pilotName"] == pilot {
			want++
		}
	}
	if pilot == "" || want == len(rosters) {
		t.Fatalf("Anvil's rosters show the pilot %q on %d of %d rows; the filter needs a pilot's rows and others", pilot, want, len(rosters))
	}
	filter := fmt.Sprintf("pilotName:eq:%q", pilot)
	filtered := listRows(t, h, "marshal", sectorPath(anvil, "squadron-rosters?columns=squadronId,userId,pilotName&limit=200&filter="+url.QueryEscape(filter)))
	if len(filtered) != want {
		t.Errorf("squadron-rosters filtered by %s gives %d rows, want %d, the pilot's own", filter, len(filtered), want)
	}
	for _, row := range filtered {
		if row["pilotName"] != pilot {
			t.Errorf("squadron-rosters filtered by %s gives %v", filter, row)
		}
	}
}

// TestNameField_aNameThePersonMayNotList pins a list for a person who may list the
// passes and their squadron's id, and not the squadrons' names: a permission table of
// the test's own, since no persona holds it. At Anvil, held to the passes read first, the
// person reads the ids; a request for the name, a sort by it and a filter by it are
// refused in words; and a request that names no columns answers the id and no name.
func TestNameField_aNameThePersonMayNotList(t *testing.T) {
	t.Parallel()

	db, _, _ := sharedWorld(t)
	h := newTestApp(db, grants{accesstypes.List: withFields("HangarPasses", "hangarId", "squadronId")})

	passes := listRows(t, h, "marshal", sectorPath(anvil, "hangar-passes?columns=id,squadronId&sort=id&limit=200"))
	if len(passes) < 2 {
		t.Fatalf("Anvil holds %d passes; the checks need two", len(passes))
	}
	ids := make([]string, 0, len(passes))
	for _, row := range passes {
		ids = append(ids, cell[string](t, row, "id"))
	}
	held := "id:in:(" + strings.Join(ids, ",") + ")"
	asked := func(query string) string {
		return sectorPath(anvil, "hangar-passes?limit=200&"+query)
	}

	const askBy = "You may not sort or filter hangar passes by the squadron name here."
	for _, tt := range []struct {
		name  string
		query string
		want  string
	}{
		{name: "the name asked for", query: "columns=id,squadronName&filter=" + url.QueryEscape(held), want: "You may not list the squadron name of hangar passes here."},
		{name: "a sort by the name", query: "columns=id,squadronId&sort=squadronName&filter=" + url.QueryEscape(held), want: askBy},
		{name: "a filter by the name", query: "columns=id,squadronId&filter=" + url.QueryEscape(held+`,squadronName:eq:"Tongs"`), want: askBy},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, body := doRequestAs(t, h, "marshal", http.MethodGet, asked(tt.query), "")
			assertStatus(t, status, http.StatusForbidden, body)
			var refusal struct {
				Message string `json:"message"`
			}
			if err := json.Unmarshal(body, &refusal); err != nil {
				t.Fatalf("json.Unmarshal(%s): %v", body, err)
			}
			if refusal.Message != tt.want {
				t.Errorf("message = %q, want %q", refusal.Message, tt.want)
			}
		})
	}

	t.Run("no columns named: the id and no name", func(t *testing.T) {
		t.Parallel()

		rows := listRows(t, h, "marshal", asked("filter="+url.QueryEscape(held)))
		if len(rows) != len(passes) {
			t.Fatalf("got %d passes, want %d", len(rows), len(passes))
		}
		for _, row := range rows {
			if _, ok := row["squadronId"]; !ok {
				t.Errorf("pass %v carries no squadronId", row)
			}
			if name, ok := row["squadronName"]; ok {
				t.Errorf("pass %v carries squadronName %v, which the person may not list", row["id"], name)
			}
		}
	})
}

// TestNameField_clientsByPartOfTheName pins a name read from a view matched by part of
// it: the client rosters' name says which table column it projects (Clients.Name) and the
// rosters project its token column, so the mission board, which shows a mission's client
// by the rosters' name, finds the rows whose client's name holds a word. The missions
// carry no client's name: their list is also asked across sectors, and a row of a
// sector's roster is named inside one sector alone. The marshal at Anvil reads the
// rosters' names first, then the board with the name beside each client's id, and the
// filter gives exactly the rows whose client's name holds "halvard".
func TestNameField_clientsByPartOfTheName(t *testing.T) {
	t.Parallel()

	_, h, _ := sharedWorld(t)

	clients := namesByID(t, h, "marshal", sectorPath(anvil, "client-rosters?columns=id,name&limit=200"), "name")
	const part = "halvard"
	for _, list := range []string{"mission-boards"} {
		rows := namedRows(t, h, "marshal", sectorPath(anvil, list+"?columns=id,clientId,clientName&sort=id&limit=200"), "clientId", "clientName")
		for _, r := range rows {
			if want := clients[r.key]; r.name != want {
				t.Errorf("%s row %s of client %s shows %q, want %q, the rosters' name", list, r.id, r.key, r.name, want)
			}
		}
		want := idsWhere(rows, func(r namedRow) bool { return strings.Contains(strings.ToLower(r.name), part) })
		if len(want) == 0 || len(want) == len(rows) {
			t.Fatalf("%q is in the client names of %d of %d %s; the filter needs some in and some out", part, len(want), len(rows), list)
		}
		if got := filteredIDs(t, h, list, "clientName:contains:"+part, rows); !slices.Equal(got, want) {
			t.Errorf("%s clientName:contains:%s = %v, want %v", list, part, got, want)
		}
	}
}

// TestNameField_groupsKeptIn pins the whole application's list of groups shown with the
// sector each is kept in by name: the governor reads every group with the sector's name
// beside its id, as the sectors' list gives it, and none beside a group of the whole
// application; and the list filtered by a sector's name gives that sector's groups.
func TestNameField_groupsKeptIn(t *testing.T) {
	t.Parallel()

	w := newIdentityWorld(t)
	status, body := doRequestAs(t, w.h, "governor", http.MethodPost, consoleAPI+"/create-crew-group", `{"name":"Fleet inspectors","description":"Headquarters' inspectors."}`)
	assertStatus(t, status, http.StatusOK, body)
	whole := cell[string](t, decodeRow(t, body), "id")
	sectors := namesByID(t, w.h, "governor", consoleAPI+"/sectors?columns=id,name", "name")

	groups := namedRows(t, w.h, "governor", consoleAPI+"/crew-listed-groups?columns=id,domainId,domainName&limit=200", "domainId", "domainName")
	kept := make(map[string]int)
	for _, g := range groups {
		if want := sectors[g.key]; g.name != want {
			t.Errorf("group %s kept in %q shows domainName %q, want %q", g.id, g.key, g.name, want)
		}
		if g.id == whole && (g.key != "" || g.name != "") {
			t.Errorf("the whole application's group %s shows domainId %q, domainName %q, want neither", g.id, g.key, g.name)
		}
		kept[g.key]++
	}
	if kept[""] == 0 || kept[anvil] == 0 {
		t.Fatalf("the groups are kept in %v; the test needs a group of the whole application and one of Anvil's", kept)
	}

	filter := fmt.Sprintf("domainName:eq:%q", sectors[anvil])
	status, body = doRequestAs(t, w.h, "governor", http.MethodGet, consoleAPI+"/crew-listed-groups?columns=id,domainId&limit=200&filter="+url.QueryEscape(filter), "")
	assertStatus(t, status, http.StatusOK, body)
	var got []string
	for _, row := range decodeRows(t, body) {
		got = append(got, cell[string](t, row, "id"))
	}
	slices.Sort(got)
	if want := idsWhere(groups, func(g namedRow) bool { return g.key == anvil }); !slices.Equal(got, want) {
		t.Errorf("%s = %v, want Anvil's groups %v", filter, got, want)
	}
}

// TestNameField_peopleNameQuery pins the lighter query the people views give their names
// through: for the crew's and the members' people of a tenant, the rows of the name query
// (NameSubquery) are the rows of the view's own query, each person's id, tenant and the
// name they are shown by, one for one, over the shared world's database.
func TestNameField_peopleNameQuery(t *testing.T) {
	t.Parallel()

	db, _, _ := sharedWorld(t)
	for _, tt := range []struct {
		auth  string
		views resource.NameViews
		view  accesstypes.Resource
	}{
		{auth: "crew", views: crewhandlers.NameViews, view: "CrewSectorUsers"},
		{auth: "members", views: membershandlers.NameViews, view: "MembersSectorUsers"},
	} {
		t.Run(tt.auth, func(t *testing.T) {
			t.Parallel()

			view, ok := tt.views[tt.view].(resource.NameSubqueryer)
			if !ok {
				t.Fatalf("the %s handlers' %s gives its names through no query of their own (resource.NameSubqueryer)", tt.auth, tt.view)
			}
			read := func(query string, params map[string]any) []string {
				t.Helper()

				var rows []string
				iter := db.Client.Single().Query(t.Context(), spanner.Statement{SQL: "SELECT Id, DomainId, DisplayName FROM (" + query + ")", Params: params})
				if err := iter.Do(func(row *spanner.Row) error {
					var id, domain, name string
					if err := row.Columns(&id, &domain, &name); err != nil {
						return errors.Wrap(err, "spanner.Row.Columns()")
					}
					rows = append(rows, id+" "+domain+" "+name)

					return nil
				}); err != nil {
					t.Fatalf("reading %s: %v", tt.view, err)
				}
				slices.Sort(rows)

				return rows
			}
			whole := read(view.Subquery())
			if len(whole) == 0 {
				t.Fatalf("the %s view holds no rows; the test needs some", tt.view)
			}
			if names := read(view.NameSubquery()); !slices.Equal(names, whole) {
				t.Errorf("the %s name query's rows =\n%v\nwant the view's own rows\n%v", tt.view, names, whole)
			}
		})
	}
}

// TestNameField_peopleJoins pins the joins of the statements a tenant's people are read
// by, for the crew's and the members' people, counted as the word JOIN: the name query a
// list shows a person's name through joins the account alone, and the list of a tenant's
// people joins the account and what its facts read. The people of a tenant are read from
// the table of each tenant's people, and those of every tenant as an array beside each
// tenant's row, which Spanner counts as no join.
func TestNameField_peopleJoins(t *testing.T) {
	t.Parallel()

	joins := regexp.MustCompile(`\bJOIN\b`)
	for _, tt := range []struct {
		auth  string
		views resource.NameViews
		view  accesstypes.Resource
		list  int
	}{
		{auth: "crew", views: crewhandlers.NameViews, view: "CrewSectorUsers", list: 11},
		{auth: "members", views: membershandlers.NameViews, view: "MembersSectorUsers", list: 3},
	} {
		t.Run(tt.auth, func(t *testing.T) {
			t.Parallel()

			view, ok := tt.views[tt.view].(resource.NameSubqueryer)
			if !ok {
				t.Fatalf("the %s handlers' %s gives its names through no query of their own (resource.NameSubqueryer)", tt.auth, tt.view)
			}
			names, _ := view.NameSubquery()
			if got := len(joins.FindAllString(names, -1)); got != 1 {
				t.Errorf("the %s name query joins %d tables, want 1, the account:\n%s", tt.view, got, names)
			}
			list, _ := view.Subquery()
			if got := len(joins.FindAllString(list, -1)); got != tt.list {
				t.Errorf("the %s list joins %d tables, want %d", tt.view, got, tt.list)
			}
		})
	}
}

// TestNameField_aPersonsNameSortedAndFilteredTwice pins a list read with a person's name
// shown, sorted by it and filtered on it twice: the marshal reads the people of Anvil's
// squadrons by name, those with a name that is not the first one's (and an account, the
// indexed column a filter names), and the list answers every such place, in the order of
// the names.
func TestNameField_aPersonsNameSortedAndFilteredTwice(t *testing.T) {
	t.Parallel()

	w := newIdentityWorld(t)
	const list = "squadron-memberships?columns=squadronId,userId,userName&limit=200"
	var names []string
	for _, row := range listRows(t, w.h, "marshal", sectorPath(anvil, list)) {
		if name, _ := row["userName"].(string); name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if len(slices.Compact(slices.Clone(names))) < 2 {
		t.Fatalf("Anvil's squadrons show %d people's names; the check needs two", len(slices.Compact(slices.Clone(names))))
	}
	first := names[0]
	want := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return name == first })
	filter := fmt.Sprintf("userId:isnotnull,userName:isnotnull,userName:ne:%q", first)
	status, body := doRequestAs(t, w.h, "marshal", http.MethodPost, sectorPath(anvil, list+"&sort=userName"), postedFilter(t, filter))
	assertStatus(t, status, http.StatusOK, body)
	var got []string
	for _, row := range decodeRows(t, body) {
		got = append(got, cell[string](t, row, "userName"))
	}
	if !slices.Equal(got, want) {
		t.Errorf("Anvil's squadron places sorted by userName and filtered by %s show the names %q, want %q", filter, got, want)
	}
}

// TestNameField_threePeoplesNames pins a statement that reads three people's names, as a
// list with three name fields reads them: each name is the lookup the list renders, the
// name of the row of the tenant's people (the name query) whose id the row names, held to
// the request's tenant. No list of the release has three, so the statement is written
// here, over Anvil's sorties, each name the pilot's. It joins three tables, one for each
// name, and answers each sortie's pilot by the name the marshal's list of Anvil's people
// gives.
func TestNameField_threePeoplesNames(t *testing.T) {
	t.Parallel()

	w := newIdentityWorld(t)
	view, ok := crewhandlers.NameViews["CrewSectorUsers"].(resource.NameSubqueryer)
	if !ok {
		t.Fatal("the crew handlers' CrewSectorUsers gives its names through no query of their own (resource.NameSubqueryer)")
	}
	query, params := view.NameSubquery()
	lookup := func(alias string) string {
		return fmt.Sprintf("(SELECT `%[1]s`.`DisplayName` FROM (%[2]s\n) AS `%[1]s` WHERE `%[1]s`.`Id` = `s`.`PilotUserId` AND `%[1]s`.`DomainId` = @tenant)", alias, query)
	}
	sql := "SELECT `s`.`Id`, " + lookup("n1") + " AS FirstName, " + lookup("n2") + " AS SecondName, " + lookup("n3") + " AS ThirdName\n" +
		"FROM `Sorties` `s`\nWHERE (SELECT `m`.`SectorId` FROM `Missions` `m` WHERE `m`.`Id` = `s`.`MissionId`) = @tenant"
	if got := len(regexp.MustCompile(`\bJOIN\b`).FindAllString(sql, -1)); got != 3 {
		t.Errorf("the statement of three people's names joins %d tables, want 3", got)
	}
	all := make(map[string]any, len(params)+1)
	for key, value := range params {
		all[key] = value
	}
	all["tenant"] = anvil
	people := namesByID(t, w.h, "marshal", sectorPath(anvil, "crew-sector-users?columns=id,displayName&limit=200"), "displayName")
	pilots := make(map[string]string)
	for _, s := range namedRows(t, w.h, "marshal", sectorPath(anvil, "sorties?columns=id,pilotUserId&limit=100"), "pilotUserId", "pilotUserName") {
		pilots[s.id] = s.key
	}
	read := 0
	if err := w.db.Single().Query(t.Context(), spanner.Statement{SQL: sql, Params: all}).Do(func(row *spanner.Row) error {
		var id string
		var first, second, third spanner.NullString
		if err := row.Columns(&id, &first, &second, &third); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		read++
		want := people[pilots[id]]
		for _, got := range []spanner.NullString{first, second, third} {
			if got.StringVal != want {
				t.Errorf("sortie %s flown by %q reads the names %v %v %v, want %q three times", id, pilots[id], first, second, third, want)

				break
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("reading three people's names: %v", err)
	}
	if read != len(pilots) || read < 2 {
		t.Errorf("the statement of three people's names read %d sorties, want Anvil's %d (two at least)", read, len(pilots))
	}
}

// TestNameField_accountsOfTheWholeApplication pins a list that shows one of the whole
// application's accounts by its username: a pilot's account is picked from the crew's
// accounts (@enumerate(CrewSessionUsers)), whose table says what its rows are known by.
// Pilots belong to no sector, so the list stands for one of an application with no
// tenants. A reader who may list the accounts' usernames reads every pilot whose account
// exists with the account's username beside its id, as the users table holds it, and the
// name is personal data as the username is: filtered by it in the URL the list is
// refused, and posted the same filter answers exactly that account's pilots. A reader who
// may not list the usernames is refused the name in words, and a request that names no
// columns answers each pilot's account id and no name.
func TestNameField_accountsOfTheWholeApplication(t *testing.T) {
	t.Parallel()

	w := newIdentityWorld(t)
	usernames := make(map[string]string)
	if err := w.db.Single().Query(t.Context(), spanner.Statement{SQL: "SELECT Id, Username FROM CrewSessionUsers"}).Do(func(row *spanner.Row) error {
		var id, username string
		if err := row.Columns(&id, &username); err != nil {
			return errors.Wrap(err, "spanner.Row.Columns()")
		}
		usernames[id] = username

		return nil
	}); err != nil {
		t.Fatalf("reading the crew's accounts: %v", err)
	}
	pilots := withFields("Pilots", "userId", "displayName")
	const asked = consoleAPI + "/pilots?columns=id,userId,userName&limit=all"

	named := newTestApp(w.db, grants{accesstypes.List: append(slices.Clone(pilots), fieldResource("CrewSessionUsers", "username"))})
	shown := 0
	pilotsOf := make(map[string][]string)
	for _, row := range listRows(t, named, "integration-test-user", asked) {
		want := usernames[cell[string](t, row, "userId")]
		if got, _ := row["userName"].(string); got != want {
			t.Errorf("pilot %v of account %v shows userName %q, want %q, the account's username", row["id"], row["userId"], got, want)
		}
		if want != "" {
			shown++
			pilotsOf[want] = append(pilotsOf[want], cell[string](t, row, "id"))
		}
	}
	if shown == 0 {
		t.Fatalf("no pilot names an account the world holds; the test needs one")
	}

	// The name is the account's username, which is personal data: a filter by it in the
	// URL is refused, and the same filter posted answers exactly that account's pilots.
	picked := slices.Sorted(maps.Keys(pilotsOf))[0]
	byName := "userName:eq:" + picked
	status, body := doRequestAs(t, named, "integration-test-user", http.MethodGet, consoleAPI+"/pilots?limit=all&filter="+url.QueryEscape(byName), "")
	assertStatus(t, status, http.StatusBadRequest, body)
	if want := "cannot filter on sensitive field in URL: userName"; !strings.Contains(string(body), want) {
		t.Errorf("the refusal = %s, want it to say %q", body, want)
	}
	status, body = doRequestAs(t, named, "integration-test-user", http.MethodPost, consoleAPI+"/pilots?columns=id,userId&limit=all", postedFilter(t, byName))
	assertStatus(t, status, http.StatusOK, body)
	var got []string
	for _, row := range decodeRows(t, body) {
		got = append(got, cell[string](t, row, "id"))
	}
	slices.Sort(got)
	if want := slices.Sorted(slices.Values(pilotsOf[picked])); !slices.Equal(got, want) {
		t.Errorf("the pilots filtered by %s, posted = %v, want the account's pilots %v", byName, got, want)
	}

	h := newTestApp(w.db, grants{accesstypes.List: pilots})
	status, body = doRequestAs(t, h, "integration-test-user", http.MethodGet, asked, "")
	assertStatus(t, status, http.StatusForbidden, body)
	var refusal struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &refusal); err != nil {
		t.Fatalf("json.Unmarshal(%s): %v", body, err)
	}
	if want := "You may not list the user name of pilots here."; refusal.Message != want {
		t.Errorf("message = %q, want %q", refusal.Message, want)
	}
	for _, row := range listRows(t, h, "integration-test-user", consoleAPI+"/pilots?limit=all") {
		if _, ok := row["userId"]; !ok {
			t.Errorf("pilot %v carries no userId", row)
		}
		if name, ok := row["userName"]; ok {
			t.Errorf("pilot %v carries userName %v, which the reader may not list", row["id"], name)
		}
	}
}

// TestNameField_groupsOfTheWholeApplication pins a list that shows one of the whole
// application's groups by its name: a member's group is a row of the crew's groups table,
// by a foreign key, and the table says what its rows are known by. The governor makes a
// group of the whole application and puts an account the test makes in it; a reader who
// may list the groups' names reads the member's row with the group's name beside its id,
// and a reader who may not, naming no columns, reads the id and no name.
func TestNameField_groupsOfTheWholeApplication(t *testing.T) {
	t.Parallel()

	w := newIdentityWorld(t)
	status, body := doRequestAs(t, w.h, "governor", http.MethodPost, consoleAPI+"/create-crew-group", `{"name":"Fleet inspectors","description":"Headquarters' inspectors."}`)
	assertStatus(t, status, http.StatusOK, body)
	group := cell[string](t, decodeRow(t, body), "id")
	inspector := makeCrewAccount(t.Context(), t, w.db, "inspector")
	status, body = doRequestAs(t, w.h, "governor", http.MethodPost, consoleAPI+"/add-crew-group-member", fmt.Sprintf(`{"groupId":%q,"userId":%q}`, group, inspector))
	assertStatus(t, status, http.StatusNoContent, body)

	members := withFields("CrewGroupMembers", "groupId", "userId")
	// memberOf is the row of the group's one member on the list as h reads it.
	memberOf := func(h http.Handler, target string) map[string]any {
		t.Helper()

		for _, row := range listRows(t, h, "integration-test-user", target) {
			if row["groupId"] == group {
				return row
			}
		}
		t.Fatalf("%s lists no member of the group %s", target, group)

		return nil
	}

	named := newTestApp(w.db, grants{accesstypes.List: append(slices.Clone(members), fieldResource("CrewGroups", "name"))})
	if row := memberOf(named, consoleAPI+"/crew-group-members?columns=groupId,userId,groupName&limit=200"); row["groupName"] != "Fleet inspectors" {
		t.Errorf("the member's row %v shows groupName %v, want %q", row, row["groupName"], "Fleet inspectors")
	}

	// The row is found by its groupId, so it carries the id.
	row := memberOf(newTestApp(w.db, grants{accesstypes.List: members}), consoleAPI+"/crew-group-members?limit=200")
	if name, ok := row["groupName"]; ok {
		t.Errorf("the member's row %v carries groupName %v, which the reader may not list", row, name)
	}
}
