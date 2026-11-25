package audit

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// storytellerScripts are the sha256 of every script storyteller inlines in a
// report (its runtime, the comments script and the charting libraries), per
// release: the only code an audit report may run. `make audit-scripts` in the
// workspace adds a storyteller release's.
//
//go:embed storyteller_scripts.json
var storytellerScriptsJSON []byte

var storytellerScripts = func() map[string]string {
	var known map[string]string
	if err := json.Unmarshal(storytellerScriptsJSON, &known); err != nil {
		panic(fmt.Sprintf("storyteller_scripts.json: %v", err))
	}
	return known
}()

// Inert script types: data a report carries, which browsers never run.
var dataScriptTypes = map[string]bool{"application/json": true, "application/octet-stream": true}

// Elements a report never needs: frames, plugins, forms, and what changes how the page loads.
var forbiddenElements = map[string]bool{
	"iframe": true, "frame": true, "frameset": true, "object": true, "embed": true,
	"applet": true, "form": true, "base": true, "portal": true, "fencedframe": true,
}

// Attributes that load a resource; they may only point into the file itself (data: or #).
var loadingAttributes = map[string]bool{
	"src": true, "srcset": true, "poster": true, "data": true, "background": true, "action": true,
	"formaction": true, "xlink:href": true, "ping": true, "manifest": true, "codebase": true,
}

var (
	badScheme   = regexp.MustCompile(`(?i)^\s*(?:javascript|vbscript|data\s*:\s*text/html|data\s*:\s*application/(?:x-)?javascript)`)
	externalCSS = regexp.MustCompile(`(?i)@import|url\(\s*['"]?\s*(?:https?:|//)|expression\s*\(|javascript:`)
)

// ReportProblems checks an audit report before it is sealed and when it is
// verified: the only scripts are storyteller's own (by hash) and inert data;
// no event handlers, javascript: links, frames, forms or outside resources.
// The registry still serves reports from their own origin in a sandbox; this
// is what keeps a hand-edited report out in the first place.
func ReportProblems(page []byte) []string {
	root, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return []string{fmt.Sprintf("not HTML: %v", err)}
	}
	var problems []string
	seen := map[string]bool{}
	problem := func(format string, args ...any) {
		message := fmt.Sprintf(format, args...)
		if !seen[message] {
			seen[message] = true
			problems = append(problems, message)
		}
	}
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode {
			name := node.Data
			if forbiddenElements[strings.ToLower(name)] {
				problem("<%s> is not allowed in an audit report", name)
			}
			if node.DataAtom == atom.Meta && node.Namespace == "" && attr(node, "http-equiv") != "" {
				problem("<meta http-equiv> is not allowed in an audit report")
			}
			if strings.EqualFold(name, "script") {
				checkScript(node, problem)
			}
			if node.DataAtom == atom.Link && node.Namespace == "" {
				if href := attr(node, "href"); !strings.HasPrefix(strings.TrimSpace(href), "data:") {
					problem("<link href=%q> loads something from outside the file", truncate(href))
				}
			}
			if node.DataAtom == atom.Style && node.FirstChild != nil && externalCSS.MatchString(node.FirstChild.Data) {
				problem("a <style> element imports or loads something from outside the file")
			}
			for _, attribute := range node.Attr {
				key := strings.ToLower(attribute.Key)
				if attribute.Namespace != "" {
					key = strings.ToLower(attribute.Namespace) + ":" + key
				}
				value := attribute.Val
				switch {
				case strings.HasPrefix(key, "on"):
					problem("event handler attribute %s= is not allowed", key)
				case badScheme.MatchString(value):
					problem("%s=%q runs code", key, truncate(value))
				case key == "style" && externalCSS.MatchString(value):
					problem("a style attribute loads something from outside the file")
				case loadingAttributes[key] || (key == "href" && isLoadingHref(node)):
					if external(value) {
						problem("%s=%q on <%s> loads something from outside the file", key, truncate(value), name)
					}
				}
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(root)
	return problems
}

func checkScript(node *html.Node, problem func(string, ...any)) {
	if src := attr(node, "src"); src != "" {
		problem("<script src=%q> loads code", truncate(src))
		return
	}
	kind := strings.ToLower(strings.TrimSpace(attr(node, "type")))
	if dataScriptTypes[kind] {
		return
	}
	var text strings.Builder
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		text.WriteString(child.Data)
	}
	digest := sha256.Sum256([]byte(text.String()))
	if _, known := storytellerScripts[hex.EncodeToString(digest[:])]; !known {
		problem("a script that is not storyteller's (sha256 %s…): reports may not run their own code",
			hex.EncodeToString(digest[:])[:12])
	}
}

// isLoadingHref: href on SVG <use> and <image>, and <link>, loads a resource; on <a> it is a link.
func isLoadingHref(node *html.Node) bool {
	switch strings.ToLower(node.Data) {
	case "use", "image", "feimage", "link":
		return true
	}
	return false
}

func external(value string) bool {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" || strings.HasPrefix(value, "data:") || strings.HasPrefix(value, "#") {
		return false
	}
	return true
}

func attr(node *html.Node, key string) string {
	for _, attribute := range node.Attr {
		if strings.EqualFold(attribute.Key, key) && attribute.Namespace == "" {
			return attribute.Val
		}
	}
	return ""
}

func truncate(value string) string {
	if len(value) > 60 {
		return value[:60] + "…"
	}
	return value
}
