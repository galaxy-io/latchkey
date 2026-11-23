package ui

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	indexFile          = "index.html"
	assetsDir          = "assets/"
	assetsCacheControl = "public, max-age=31536000, immutable"
	indexCacheControl  = "no-cache"
)

// fontSources are where @galaxy-io/dls/fonts.css loads its fonts from.
var fontSources = []string{"https://cdn.getgalaxy.io", "https://fonts.gstatic.com"}

// Vite writes the theme boot script and style into index.html as bare
// <script> and <style> elements. Their hashes, and those of runtimeStyles,
// are the only inline code the policy allows. The runtime config script has
// attributes and is data, so it needs none.
var (
	inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	inlineStyle  = regexp.MustCompile(`(?s)<style>(.*?)</style>`)
)

// runtimeStyles are the <style> elements components render, allowed by
// hash. Radix ScrollArea, inside the DLS, hides native scrollbars with this
// one. If a DLS upgrade changes it, the browser console names the new hash.
var runtimeStyles = []string{
	`[data-radix-scroll-area-viewport]{scrollbar-width:none;-ms-overflow-style:none;-webkit-overflow-scrolling:touch;}[data-radix-scroll-area-viewport]::-webkit-scrollbar{display:none}`,
}

// basePolicy is the policy for a page with no inline script or style.
var basePolicy = contentSecurityPolicy(nil, nil, nil)

// spaHandler serves the files in build and falls back to index.html, rendered
// with cfg, for client routes, so deep links load the app. Hashed files under
// assets/ are cached forever, a missing one is a 404, and index.html is always
// revalidated. Only GET and HEAD are served, so a call to an RPC the server
// does not serve is a 404, not the app.
func spaHandler(build fs.FS, cfg Config) (http.Handler, error) {
	index, err := fs.ReadFile(build, indexFile)
	if err != nil {
		return nil, err
	}
	if index, err = renderIndex(index, cfg); err != nil {
		return nil, err
	}
	styles := inlineHashes(inlineStyle, index)
	for _, style := range runtimeStyles {
		styles = append(styles, hashSource([]byte(style)))
	}
	policy := contentSecurityPolicy(inlineHashes(inlineScript, index), styles, cfg.OIDC.origins())
	fileServer := http.FileServerFS(build)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		setSecurityHeaders(w.Header(), policy)
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		isAsset := strings.HasPrefix(name, assetsDir)
		if name != "" && name != indexFile && isFile(build, name) {
			if isAsset {
				w.Header().Set("Cache-Control", assetsCacheControl)
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		if isAsset && path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", indexCacheControl)
		http.ServeContent(w, r, indexFile, time.Time{}, bytes.NewReader(index))
	}), nil
}

func isFile(build fs.FS, name string) bool {
	info, err := fs.Stat(build, name)
	return err == nil && !info.IsDir()
}

// contentSecurityPolicy allows the app's own files, the inline elements
// with the given hashes, the DLS fonts, product logos and calls to this
// origin and the identity provider's, and nothing else.
func contentSecurityPolicy(scriptHashes, styleHashes, idpOrigins []string) string {
	return strings.Join([]string{
		"default-src 'none'",
		strings.Join(append([]string{"script-src 'self'"}, scriptHashes...), " "),
		strings.Join(append([]string{"style-src 'self'"}, styleHashes...), " "),
		// React and the DLS set style attributes, which cannot run code.
		"style-src-attr 'unsafe-inline'",
		strings.Join(append([]string{"font-src 'self'"}, fontSources...), " "),
		// Products register https logos, and Vite inlines small images as
		// data URLs. An image cannot run code, and the referrer policy keeps
		// the page's URL from the logo's host.
		"img-src 'self' data: https:",
		strings.Join(append([]string{"connect-src 'self'"}, idpOrigins...), " "),
		"manifest-src 'self'",
		"base-uri 'none'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
}

func inlineHashes(element *regexp.Regexp, page []byte) []string {
	matches := element.FindAllSubmatch(page, -1)
	hashes := make([]string, 0, len(matches))
	for _, match := range matches {
		hashes = append(hashes, hashSource(match[1]))
	}
	return hashes
}

// hashSource is the CSP source expression that allows inline code.
func hashSource(code []byte) string {
	sum := sha256.Sum256(code)
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

func setSecurityHeaders(h http.Header, policy string) {
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}
