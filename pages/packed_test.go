package pages_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	lua "github.com/taybart/midnight"
	"github.com/taybart/midnight/pages"
)

// File finds a page, and the modules next to it, in the packed fs
func TestFilePacked(t *testing.T) {
	t.Chdir(t.TempDir())
	lua.SetFS(fstest.MapFS{
		"site/home.mn":  {Data: []byte("local title = require('title')\nreturn <h1>{title}</h1>")},
		"site/title.mn": {Data: []byte("return 'packed page'")},
	})
	t.Cleanup(func() { lua.SetFS(nil) })
	eng := pages.New(pages.Options{OnError: func(_ *http.Request, err error) { t.Error(err) }})
	defer eng.Close()
	ts := httptest.NewServer(eng.File("site/home.mn"))
	defer ts.Close()

	res, html := get(t, ts.URL)
	if res.StatusCode != 200 || !strings.Contains(html, ">packed page</h1>") {
		t.Errorf("%d\n%s", res.StatusCode, html)
	}
}
