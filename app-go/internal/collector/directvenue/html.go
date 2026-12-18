package directvenue

import (
	"net/url"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

var bezKassiraEventPath = regexp.MustCompile(`^/[a-z0-9-]+-([1-9][0-9]{0,17})/$`)

var ticketProEventPath = regexp.MustCompile(`^/(?:ru/event|bilety-na-koncert)/[a-z0-9-]+/?$`)

func ticketProEventURL(root *html.Node) string {
	for node := range root.Descendants() {
		if node.Type != html.ElementNode || node.Data != "a" {
			continue
		}
		link, err := url.Parse(attribute(node, "href"))
		if err == nil && link.Scheme == "https" && link.User == nil &&
			(link.Host == "ticketpro.by" || link.Host == "www.ticketpro.by") && ticketProEventPath.MatchString(link.Path) {
			return link.String()
		}
	}
	return ""
}

func sourcePath(baseURL, raw string) string {
	ref, err := url.Parse(raw)
	if err != nil || raw == "" || ref.User != nil {
		return ""
	}
	base, _ := url.Parse(baseURL)
	ref = base.ResolveReference(ref)
	if ref.Scheme != base.Scheme || ref.Host != base.Host {
		return ""
	}
	return ref.RequestURI()
}

func findClass(root *html.Node, class string) *html.Node {
	if root != nil {
		for node := range root.Descendants() {
			if hasClass(node, class) {
				return node
			}
		}
	}
	return nil
}

func findElement(root *html.Node, tag string) *html.Node {
	if root != nil {
		for node := range root.Descendants() {
			if node.Type == html.ElementNode && node.Data == tag {
				return node
			}
		}
	}
	return nil
}

func hasClass(node *html.Node, name string) bool {
	for _, class := range strings.Fields(attribute(node, "class")) {
		if class == name {
			return true
		}
	}
	return false
}

func attribute(node *html.Node, name string) string {
	if node != nil {
		for _, attr := range node.Attr {
			if attr.Key == name {
				return attr.Val
			}
		}
	}
	return ""
}

func nodeText(node *html.Node) string {
	var text strings.Builder
	if node != nil {
		for child := range node.Descendants() {
			if child.Type == html.TextNode {
				text.WriteString(child.Data)
			}
		}
	}
	return strings.Join(strings.Fields(text.String()), " ")
}
