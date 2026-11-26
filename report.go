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
	"unicode/utf8"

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

// SVG animation elements: one that animates a link's href can turn it into a
// javascript: URL while the page runs, out of reach of an attribute check.
var animationElements = map[string]bool{
	"animate": true, "set": true, "animatemotion": true, "animatetransform": true, "animatecolor": true,
}

var (
	badScheme   = regexp.MustCompile(`(?i)^\s*(?:javascript|vbscript|data\s*:\s*text/html|data\s*:\s*application/(?:x-)?javascript)`)
	externalCSS = regexp.MustCompile(`(?i)@import|url\(\s*['"]?\s*(?:https?:|//)|expression\s*\(|javascript:`)
	urlScheme   = regexp.MustCompile(`^([a-z][a-z0-9+.\-]*):`)
	// Where a link may point besides the page itself: the web, mail, and inline raster images.
	linkSchemes = map[string]bool{"http": true, "https": true, "mailto": true}
	imageData   = regexp.MustCompile(`^data:image/(?:png|jpeg|gif|webp|avif)[;,]`)
)

// urlValue is an attribute value as a browser's URL parser reads it: without
// leading and trailing control characters and spaces, and without any tab or
// newline, so `java&#9;script:` and `&#1;javascript:` are seen as javascript:.
func urlValue(value string) string {
	value = strings.TrimFunc(value, func(r rune) bool { return r <= ' ' })
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, value)
}

// encodingProblems: a report is read as UTF-8 here, so a browser must read it
// the same way. A UTF-16 byte-order mark overrides even the server's charset,
// and the page a browser runs is then not the one that was checked.
func encodingProblems(page []byte) []string {
	switch {
	case bytes.HasPrefix(page, []byte{0xFE, 0xFF}), bytes.HasPrefix(page, []byte{0xFF, 0xFE}):
		return []string{"starts with a UTF-16 byte-order mark: a report must be UTF-8"}
	case !utf8.Valid(page):
		return []string{"is not valid UTF-8: a report must be UTF-8"}
	case bytes.IndexByte(page, 0) >= 0:
		return []string{"contains a NUL byte"}
	}
	return nil
}

// ReportProblems checks an audit report before it is sealed and when it is
// verified: UTF-8 only; the only scripts are storyteller's own (by hash) and
// inert data; no event handlers, frames, forms or outside resources; links
// only to the web, mail or within the page. The registry never shows a
// report's HTML (it shows the sealed PDF); this protects whoever opens the
// HTML itself.
func ReportProblems(page []byte) []string {
	if problems := encodingProblems(page); problems != nil {
		return problems
	}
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
			if node.DataAtom == atom.Meta && node.Namespace == "" {
				if charset := strings.ToLower(strings.TrimSpace(attr(node, "charset"))); charset != "" && charset != "utf-8" && charset != "utf8" {
					problem("<meta charset=%q>: a report must be UTF-8", truncate(charset))
				}
			}
			if strings.EqualFold(name, "script") {
				checkScript(node, problem)
			}
			if node.DataAtom == atom.Link && node.Namespace == "" {
				if href := attr(node, "href"); !strings.HasPrefix(strings.ToLower(urlValue(href)), "data:") {
					problem("<link href=%q> loads something from outside the file", truncate(href))
				}
			}
			if animationElements[strings.ToLower(name)] {
				switch strings.ToLower(urlValue(attr(node, "attributeName"))) {
				case "href", "xlink:href":
					problem("<%s> animates a link's href", name)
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
				case badScheme.MatchString(urlValue(value)):
					problem("%s=%q runs code", key, truncate(value))
				case key == "style" && externalCSS.MatchString(value):
					problem("a style attribute loads something from outside the file")
				case loadingAttributes[key] || (key == "href" && isLoadingHref(node)):
					if external(value) {
						problem("%s=%q on <%s> loads something from outside the file", key, truncate(value), name)
					}
				case key == "href" && !linkAllowed(value):
					problem("href=%q on <%s> is not a link to the web, mail or within the report", truncate(value), name)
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
	value = strings.ToLower(urlValue(value))
	if value == "" || strings.HasPrefix(value, "data:") || strings.HasPrefix(value, "#") {
		return false
	}
	return true
}

// linkAllowed: a link (href on <a>, <area>, SVG <a>) may go to the web, to mail,
// to an inline raster image or within the report; no other scheme.
func linkAllowed(value string) bool {
	value = strings.ToLower(urlValue(value))
	scheme := urlScheme.FindStringSubmatch(value)
	if scheme == nil {
		return true
	}
	return linkSchemes[scheme[1]] || imageData.MatchString(value)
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
