package transition

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/cmd/impulse/internal/jsonedit"
)

// cloneAngularProject returns angular.json with the project named to added from entry,
// another workspace's entry of the project named from (the skeleton's browser project, as
// the reference rendering declares it): every string that names the source project names
// the new one, the dev server takes the port and serves under /to, and the build gets the
// matching base href. It follows the member of projects named after, or the last member
// where none is. The edits are made where the values stand, so the file keeps its layout.
func cloneAngularProject(data, entry []byte, from, after, to string, port int) ([]byte, error) {
	doc, err := jsonedit.Parse(data)
	if err != nil {
		return nil, err
	}
	projects := doc.At("projects")
	if projects == nil || projects.Kind != jsonedit.Object || len(projects.Members) == 0 {
		return nil, errors.New("angular.json has no projects")
	}
	if projects.Member(to) != nil {
		return nil, errors.Newf("project %q already exists", to)
	}
	anchor := projects.Member(after)
	if anchor == nil {
		anchor = &projects.Members[len(projects.Members)-1]
	}

	// The new project is the entry with the edits made inside it.
	source, err := jsonedit.Parse(entry)
	if err != nil {
		return nil, err
	}
	if source.Root.Kind != jsonedit.Object {
		return nil, errors.Newf("project %q is not an object", from)
	}
	set := renamedStrings(source.Root, from, to)
	if serve := source.At("architect", "serve"); serve != nil && port > 0 {
		for _, n := range numbersAt(serve, "port") {
			set[n] = strconv.Itoa(port)
		}
	}
	inserts := mountEdits(source.Root, "/"+to, set)
	clone, err := source.Apply(append(setEdits(set), inserts...)...)
	if err != nil {
		return nil, err
	}

	return doc.Apply(jsonedit.InsertMemberAfter(projects, anchor, to, string(clone)))
}

// renameAngularProject returns angular.json with the project named from renamed to: its
// member of projects, the strings in its entry that name it, a defaultProject that names
// it, and, where both ports are known, each port of its development server that is the old
// one, set to the new. The edits are made where the values stand, so the file keeps its
// layout.
func renameAngularProject(data []byte, from, to string, oldPort, port int) ([]byte, error) {
	doc, _, project, err := angularProject(data, from)
	if err != nil {
		return nil, err
	}
	set := renamedStrings(project.Value, from, to)
	if def := doc.Root.Member("defaultProject"); def != nil && def.Value.Kind == jsonedit.String && def.Value.Str == from {
		set[def.Value] = to
	}
	if architect := project.Value.Member("architect"); architect != nil && oldPort > 0 && port > 0 {
		if serve := architect.Value.Member("serve"); serve != nil {
			for _, n := range numbersAt(serve.Value, "port") {
				if string(data[n.Start:n.End]) == strconv.Itoa(oldPort) {
					set[n] = strconv.Itoa(port)
				}
			}
		}
	}

	return doc.Apply(append(setEdits(set), jsonedit.RenameKey(project, to))...)
}

// mountAngularProject returns angular.json with the named project served under the mount
// path. The edits are made where the values stand, so the file keeps its layout.
func mountAngularProject(data []byte, name, mount string) ([]byte, error) {
	doc, _, project, err := angularProject(data, name)
	if err != nil {
		return nil, err
	}
	set := map[*jsonedit.Node]string{}
	inserts := mountEdits(project.Value, mount, set)

	return doc.Apply(append(setEdits(set), inserts...)...)
}

// removeAngularProject returns angular.json without the named project's entry, the comma
// that joined it to its neighbor included.
func removeAngularProject(data []byte, name string) ([]byte, error) {
	doc, projects, project, err := angularProject(data, name)
	if err != nil {
		return nil, err
	}

	return doc.Apply(jsonedit.RemoveMember(projects, project))
}

// angularProject reads angular.json and finds the named project's member of its projects.
func angularProject(data []byte, name string) (*jsonedit.Doc, *jsonedit.Node, *jsonedit.Member, error) {
	doc, err := jsonedit.Parse(data)
	if err != nil {
		return nil, nil, nil, err
	}
	projects := doc.At("projects")
	if projects == nil || projects.Kind != jsonedit.Object {
		return nil, nil, nil, errors.Newf("project %q not found in angular.json", name)
	}
	project := projects.Member(name)
	if project == nil {
		return nil, nil, nil, errors.Newf("project %q not found in angular.json", name)
	}
	if project.Value.Kind != jsonedit.Object {
		return nil, nil, nil, errors.Newf("project %q is not an object", name)
	}

	return doc, projects, project, nil
}

// mountEdits serves the project's entry under the mount path: every string member named
// servePath is set to the path, and the build's baseHref to the path with a trailing slash,
// each in set; where the entry has none, the member is inserted before the first proxyConfig
// (servePath) or outputPath (baseHref) in the file's order, and the insertions are returned.
// Where neither the member nor its neighbor is there, nothing is set.
func mountEdits(project *jsonedit.Node, mount string, set map[*jsonedit.Node]string) []jsonedit.Edit {
	var inserts []jsonedit.Edit
	for _, m := range []struct{ key, value, neighbor string }{
		{key: "servePath", value: mount, neighbor: "proxyConfig"},
		{key: "baseHref", value: basePath(mount), neighbor: "outputPath"},
	} {
		found := false
		var neighbor *placedMember
		for _, member := range membersOf(project) {
			switch {
			case member.m.Key == m.key && member.m.Value.Kind == jsonedit.String:
				set[member.m.Value] = m.value
				found = true
			case member.m.Key == m.neighbor && neighbor == nil:
				neighbor = &member
			}
		}
		if !found && neighbor != nil {
			inserts = append(inserts, jsonedit.InsertMemberBefore(neighbor.obj, neighbor.m, m.key, quoteJSON(m.value)))
		}
	}

	return inserts
}

// basePath is the browser base path of an application at the mount path: the path with a
// trailing slash, / at the root.
func basePath(mount string) string {
	trimmed := strings.Trim(mount, "/")
	if trimmed == "" {
		return "/"
	}

	return "/" + trimmed + "/"
}

// placedMember is a member of an object in a subtree, with the object it stands in.
type placedMember struct {
	obj *jsonedit.Node
	m   *jsonedit.Member
}

// membersOf lists every member of every object under the node, the node's own included, in
// the file's order.
func membersOf(n *jsonedit.Node) []placedMember {
	var members []placedMember
	switch n.Kind {
	case jsonedit.Object:
		for i := range n.Members {
			members = append(members, placedMember{obj: n, m: &n.Members[i]})
			members = append(members, membersOf(n.Members[i].Value)...)
		}
	case jsonedit.Array:
		for _, e := range n.Elems {
			members = append(members, membersOf(e)...)
		}
	default:
	}

	return members
}

// numbersAt lists the numbers under the node at the key.
func numbersAt(n *jsonedit.Node, key string) []*jsonedit.Node {
	var numbers []*jsonedit.Node
	for _, member := range membersOf(n) {
		if member.m.Key == key && member.m.Value.Kind == jsonedit.Number {
			numbers = append(numbers, member.m.Value)
		}
	}

	return numbers
}

// renamedStrings finds the strings of a project's entry that name the project: every string
// value under it (no key) in which the name stands as a whole segment, a segment ending at
// the string's start or end, "/" or ":". It returns each with the segments renamed. The
// project's own prefix, the selector prefix of its components, is no name of the project.
func renamedStrings(project *jsonedit.Node, from, to string) map[*jsonedit.Node]string {
	set := map[*jsonedit.Node]string{}
	var walk func(n *jsonedit.Node)
	walk = func(n *jsonedit.Node) {
		switch n.Kind {
		case jsonedit.Object:
			for i := range n.Members {
				if n == project && n.Members[i].Key == "prefix" {
					continue
				}
				walk(n.Members[i].Value)
			}
		case jsonedit.Array:
			for _, e := range n.Elems {
				walk(e)
			}
		case jsonedit.String:
			if renamed := renameSegments(n.Str, from, to); renamed != n.Str {
				set[n] = renamed
			}
		default:
		}
	}
	walk(project)

	return set
}

// renameSegments writes each segment of the value that is from as to, a segment being what
// stands between the value's start or end, "/" and ":".
func renameSegments(value, from, to string) string {
	var b strings.Builder
	segment := 0
	for i := 0; i <= len(value); i++ {
		if i < len(value) && value[i] != '/' && value[i] != ':' {
			continue
		}
		if value[segment:i] == from {
			b.WriteString(to)
		} else {
			b.WriteString(value[segment:i])
		}
		if i < len(value) {
			b.WriteByte(value[i])
		}
		segment = i + 1
	}

	return b.String()
}

// setEdits are the edits that write each node's new value: a number's digits as they are, a
// string's quoted.
func setEdits(set map[*jsonedit.Node]string) []jsonedit.Edit {
	edits := make([]jsonedit.Edit, 0, len(set))
	for n, value := range set {
		if n.Kind == jsonedit.Number {
			edits = append(edits, jsonedit.SetRaw(n, value))

			continue
		}
		edits = append(edits, jsonedit.SetString(n, value))
	}

	return edits
}

// quoteJSON writes the value as a JSON string, with "<", ">" and "&" as they are, as
// jsonedit.SetString writes one.
func quoteJSON(value string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	// A string always encodes.
	_ = enc.Encode(value)

	return strings.TrimSuffix(b.String(), "\n")
}
