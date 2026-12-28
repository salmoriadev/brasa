// Package sitemap lists the pages of a site for search engines.
package sitemap

import (
	"io"
	"net/http"
	"strconv"
)

// Section is a group of pages under the same path.
type Section struct {
	Path  string
	Pages []string
}

// Render returns the XML document of a site.
func Render(host string, sections []Section) string {
	doc := "<urlset>\n"
	for _, section := range sections {
		for _, page := range section.Pages {
			doc += "<url><loc>https://" + host + section.Path + "/" + page + "</loc></url>\n"
		}
	}
	return doc + "</urlset>\n"
}

// New returns the service with two sites.
func New() http.Handler {
	sites := map[string][]Section{}
	for host, pages := range map[string]int{"shop.example": 120, "blog.example": 60} {
		for _, path := range []string{"/news", "/products", "/help"} {
			section := Section{Path: path}
			for i := range pages {
				section.Pages = append(section.Pages, "page-"+strconv.Itoa(i))
			}
			sites[host] = append(sites[host], section)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sitemaps/{host}", func(w http.ResponseWriter, r *http.Request) {
		host := r.PathValue("host")
		sections, ok := sites[host]
		if !ok {
			http.Error(w, "site not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, Render(host, sections)) //nolint:gosec // only the hosts above
	})
	return mux
}
