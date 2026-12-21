package transition

import (
	_ "embed"
	"io/fs"
	"strings"
	"text/template"

	"github.com/go-playground/errors/v5"

	"github.com/impulseframework/impulse/cmd/impulse/internal/skeleton"
)

// The comment at the head of the Procfile describes its processes, and the promotion to
// the sites layout renames them. The comment follows by the README's rule: it is written
// for the sites layout only while it is still the one impulse new wrote, and a comment the
// author changed is left as it is with the tool's handed over.

// sitesProcfileHeader is the comment at the head of the Procfile of an application in the
// sites layout, as the promotion writes it: a template over the two sites the promotion
// leaves, which its overmind line names. Everything else in it is said of every site by
// rule, so a later site makes none of it false.
//
//go:embed procfile_sites_header.txt
var sitesProcfileHeader string

// sitesProcfileHeaderTemplate parses sitesProcfileHeader once.
var sitesProcfileHeaderTemplate = template.Must(template.New("procfile header").Parse(sitesProcfileHeader))

// flatProxied is how the starting application's Procfile comment says what its browser
// process proxies.
const flatProxied = "with /api proxied to it"

// procfileHeaderEnd is where the comment at the head of a Procfile ends: after the last of
// its first lines that are comments.
func procfileHeaderEnd(procfile string) int {
	end := 0
	for line := range strings.Lines(procfile) {
		if !strings.HasPrefix(line, "#") {
			break
		}
		end += len(line)
	}

	return end
}

// startingProcfileHeaders are the comments at the head of the Procfile that are the tool's
// for the flat layout: the one impulse new writes, and the same with the default outlet's
// API named where it is now, as it reads once the console has moved under its own path.
func startingProcfileHeaders(api string) ([]string, error) {
	tree, err := skeleton.FS(skeleton.Base)
	if err != nil {
		return nil, errors.Wrap(err, "skeleton.FS()")
	}
	data, err := fs.ReadFile(tree, "Procfile")
	if err != nil {
		return nil, errors.Wrap(err, "fs.ReadFile()")
	}
	header := string(data[:procfileHeaderEnd(string(data))])

	return []string{header, strings.Replace(header, flatProxied, "with /"+strings.Trim(api, "/")+" proxied to it", 1)}, nil
}

// promoteProcfileHeader writes the sites layout's comment at the head of the Procfile's
// text where the comment there is still the tool's for the flat layout, and reports
// whether it did. It answers the sites layout's comment either way, for the hand-over of a
// comment the author changed, and none for a Procfile that opens with no comment.
func (s Site) promoteProcfileHeader(procfile string, flat flatBrowsers) (edited, sites string, written bool, err error) {
	end := procfileHeaderEnd(procfile)
	if end == 0 {
		return procfile, "", false, nil
	}
	var b strings.Builder
	if err := sitesProcfileHeaderTemplate.Execute(&b, struct{ Existing, New string }{s.Existing, s.Name}); err != nil {
		return "", "", false, errors.Wrap(err, "template.Template.Execute()")
	}
	starting, err := startingProcfileHeaders(flat.api)
	if err != nil {
		return "", "", false, err
	}
	for _, header := range starting {
		if sameWords(procfile[:end], header) {
			return b.String() + procfile[end:], b.String(), true, nil
		}
	}

	return procfile, b.String(), false, nil
}
