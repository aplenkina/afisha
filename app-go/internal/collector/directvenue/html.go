package directvenue

import (
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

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
