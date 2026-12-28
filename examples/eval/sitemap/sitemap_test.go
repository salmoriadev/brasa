package sitemap

import (
	"strconv"
	"testing"
)

func TestRender(t *testing.T) {
	got := Render("a.example", []Section{{"/x", []string{"1", "2"}}, {"/empty", nil}, {"/y", []string{"3"}}})
	want := "<urlset>\n" +
		"<url><loc>https://a.example/x/1</loc></url>\n" +
		"<url><loc>https://a.example/x/2</loc></url>\n" +
		"<url><loc>https://a.example/y/3</loc></url>\n" +
		"</urlset>\n"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := Render("a", nil); got != "<urlset>\n</urlset>\n" {
		t.Errorf("empty site %q", got)
	}
}

func BenchmarkRender(b *testing.B) {
	section := Section{Path: "/products"}
	for i := range 200 {
		section.Pages = append(section.Pages, "page-"+strconv.Itoa(i))
	}
	b.ReportAllocs()
	for b.Loop() {
		if Render("a.example", []Section{section}) == "" {
			b.Fatal("empty")
		}
	}
}
