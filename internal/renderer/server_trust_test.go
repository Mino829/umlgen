package renderer

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

const testSVG = `<svg xmlns="http://www.w3.org/2000/svg"></svg>`

func TestServerURLMustBeHTTPWithHost(t *testing.T) {
	for address, valid := range map[string]bool{
		"http://example.com":                 true,
		"https://example.com:8443/plantuml/": true,
		"HTTPS://Example.com/plantuml":       true,
		"https://user:secret@example.com/p":  true,
		"":                                   false,
		"example.com/plantuml":               false,
		"//example.com/plantuml":             false,
		"file:///tmp/plantuml":               false,
		"ftp://example.com/plantuml":         false,
		"unix:///var/run/plantuml.sock":      false,
		"http://":                            false,
		"http:///plantuml":                   false,
		"https://:8443/plantuml":             false,
		"http:example.com":                   false,
		"http://exa mple.com":                false,
	} {
		err := Config{Type: TypeServer, ServerURL: address}.Validate()
		if (err == nil) != valid {
			t.Errorf("Validate(%q) = %v, want valid=%t", address, err, valid)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("Validate(%q) disclosed the address: %v", address, err)
		}
	}
	// Other renderers ignore the address, as before.
	if err := (Config{Type: TypeLocal, ServerURL: "not a url"}).Validate(); err != nil {
		t.Fatalf("local renderer validated the server address: %v", err)
	}
}

func TestServerHostOmitsCredentialsAndPath(t *testing.T) {
	cfg := Config{Type: TypeServer, ServerURL: "https://user:secret@example.com:8443/plantuml?token=t"}
	if got := cfg.ServerHost(); got != "https://example.com:8443" {
		t.Fatalf("ServerHost() = %q", got)
	}
}

func TestServerRequestKeepsConfiguredPath(t *testing.T) {
	for _, suffix := range []string{"/plantuml", "/plantuml/", ""} {
		var path atomic.Value
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path.Store(r.URL.Path)
			_, _ = io.WriteString(w, testSVG)
		}))
		puml, _, _ := serverLimitInput(t, false)
		out, err := Render("svg", puml, Config{Type: TypeServer, ServerURL: server.URL + suffix})
		server.Close()
		if err != nil || out != outputPath(puml, "svg") {
			t.Fatalf("suffix %q: output=%q err=%v", suffix, out, err)
		}
		encoded, err := encodePlantUML([]byte("@startuml\nclass A\n@enduml\n"))
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.TrimSuffix(suffix, "/") + "/svg/" + encoded; path.Load() != want {
			t.Fatalf("suffix %q: request path = %q, want %q", suffix, path.Load(), want)
		}
	}
}

func TestServerRedirectIsNotFollowed(t *testing.T) {
	var followed atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Add(1)
		_, _ = io.WriteString(w, testSVG)
	}))
	defer target.Close()
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+r.URL.Path, status)
		}))
		puml, _, source := serverLimitInput(t, false)
		image := outputPath(puml, "svg")
		out, err := Render("svg", puml, Config{Type: TypeServer, ServerURL: server.URL})
		server.Close()
		if err == nil || out != "" || !strings.Contains(err.Error(), "redirects are not followed") {
			t.Fatalf("status %d: output=%q err=%v", status, out, err)
		}
		if strings.Contains(err.Error(), "/svg/") || strings.Contains(err.Error(), target.URL) {
			t.Fatalf("status %d: error names the redirect target: %v", status, err)
		}
		if _, statErr := os.Stat(image); !os.IsNotExist(statErr) {
			t.Fatalf("status %d: redirect response was written: %v", status, statErr)
		}
		assertServerInputRetained(t, puml, source)
		assertNoServerStagingFiles(t, puml)
	}
	if count := followed.Load(); count != 0 {
		t.Fatalf("diagram was sent to the redirect target %d time(s)", count)
	}
}

func TestIsImage(t *testing.T) {
	for _, test := range []struct {
		format, head string
		want         bool
	}{
		{"svg", testSVG, true},
		{"svg", "<svg>", true},
		{"svg", "<svg/>", true},
		{"svg", "<svg\n width=\"1\"", true},
		{"svg", `<?xml version="1.0" encoding="us-ascii" standalone="no"?><svg xmlns="http://www.w3.org/2000/svg"`, true},
		{"svg", "\xef\xbb\xbf<?xml version=\"1.0\"?>\n<!-- generated -->\n<?plantuml 1.2026.6?>\n<svg ", true},
		{"svg", "", false},
		{"svg", "<svgx>", false},
		{"svg", "<svg", false},
		{"svg", "<!DOCTYPE html><html><body><svg></svg>", false},
		{"svg", "<html><svg></svg></html>", false},
		{"svg", "<?xml version=\"1.0\"?><html><svg>", false},
		{"svg", "<?xml version=\"1.0\"", false},
		{"svg", "<!-- <svg> ", false},
		{"svg", "Not Found <svg>", false},
		{"svg", "{\"error\":\"<svg>\"}", false},
		{"svg", "\x89PNG\r\n\x1a\n", false},
		{"png", "\x89PNG\r\n\x1a\nIHDR", true},
		{"png", "\x89PNG\r\n", false},
		{"png", "PNG", false},
		{"png", testSVG, false},
		{"png", "<html>", false},
	} {
		if got := isImage(test.format, []byte(test.head)); got != test.want {
			t.Errorf("isImage(%q, %q) = %t, want %t", test.format, test.head, got, test.want)
		}
	}
}

func TestServerResponseMustBeRequestedImage(t *testing.T) {
	png := string(pngSignature) + "image data"
	for _, test := range []struct {
		name, format, contentType, body string
		valid                           bool
	}{
		{"svg", "svg", "image/svg+xml", testSVG, true},
		{"svg with declaration", "svg", "image/svg+xml", `<?xml version="1.0" encoding="us-ascii" standalone="no"?>` + testSVG, true},
		{"png", "png", "image/png", png, true},
		{"png labelled as text", "png", "text/plain", png, true},
		{"html as svg", "svg", "image/svg+xml", "<html><body>Sign in</body></html>", false},
		{"text as svg", "svg", "text/plain", "upstream unavailable", false},
		{"png as svg", "svg", "image/svg+xml", png, false},
		{"html as png", "png", "image/png", "<html><body>Sign in</body></html>", false},
		{"svg as png", "png", "image/png", testSVG, false},
	} {
		for _, existing := range []bool{false, true} {
			t.Run(test.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", test.contentType)
					_, _ = io.WriteString(w, test.body)
				}))
				defer server.Close()
				puml, _, source := serverLimitInput(t, false)
				image := outputPath(puml, test.format)
				if existing {
					if err := os.WriteFile(image, []byte("previous image"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				out, err := Render(test.format, puml, Config{Type: TypeServer, ServerURL: server.URL})
				if test.valid {
					data, readErr := os.ReadFile(image)
					if err != nil || out != image || readErr != nil || string(data) != test.body {
						t.Fatalf("image rejected: output=%q err=%v data=%q readErr=%v", out, err, data, readErr)
					}
				} else {
					if err == nil || out != "" || !strings.Contains(err.Error(), "is not "+strings.ToUpper(test.format)+" data") {
						t.Fatalf("unexpected content accepted: output=%q err=%v", out, err)
					}
					assertFailedServerOutput(t, image, existing)
				}
				assertServerInputRetained(t, puml, source)
				assertNoServerStagingFiles(t, puml)
			})
		}
	}
}

func TestServerErrorsOmitEncodedDiagram(t *testing.T) {
	puml, _, _ := serverLimitInput(t, false)
	encoded, err := encodePlantUML([]byte("@startuml\nclass A\n@enduml\n"))
	if err != nil {
		t.Fatal(err)
	}
	requireRedacted := func(t *testing.T, err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want it to contain %q", err, want)
		}
		if strings.Contains(err.Error(), encoded[:8]) {
			t.Fatalf("error echoes the encoded diagram: %v", err)
		}
	}
	t.Run("unreachable server", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		address := server.URL
		server.Close()
		_, err := Render("svg", puml, Config{Type: TypeServer, ServerURL: address})
		requireRedacted(t, err, "PlantUML server request failed")
	})
	t.Run("diagnostic echoing the request", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "no route for "+r.URL.Path+" here", http.StatusNotFound)
		}))
		defer server.Close()
		_, err := Render("svg", puml, Config{Type: TypeServer, ServerURL: server.URL})
		requireRedacted(t, err, "404 Not Found: no route for /svg/<diagram> here")
	})
	t.Run("diagnostic cut inside the request", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "bad request "+r.URL.Path[:len(r.URL.Path)-4], http.StatusBadRequest)
		}))
		defer server.Close()
		_, err := Render("svg", puml, Config{Type: TypeServer, ServerURL: server.URL})
		requireRedacted(t, err, "400 Bad Request: bad request /svg/<diagram>")
	})
}
