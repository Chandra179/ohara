package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Chandra179/trafae/server/internal/books"
)

const exactISBN = "9780123456789"

func libgenRow(id, md5, title, author, year, size, extension string) string {
	return fmt.Sprintf(`<tr><td><a href="file.php?id=%s">%s</a><a href="ads.php?md5=%s">download</a></td><td>%s</td><td>Publisher</td><td>%s</td><td>English</td><td>300</td><td>%s</td><td>%s</td><td>mirror</td></tr>`, id, title, md5, author, year, size, extension)
}

func libgenFileJSON(id, md5, extension, editionID string) string {
	return fmt.Sprintf(`{"%s":{"md5":"%s","filesize":"2.5 MB","extension":"%s","editions":{"0":{"e_id":"%s"}}}}`, id, md5, extension, editionID)
}

func libgenEditionJSON(id, isbn string) string {
	return fmt.Sprintf(`{"%s":{"title":"Biology","author":"Ada Author","year":"2022","add":{"ISBN":{"name_en":"ISBN","value":"%s"},"language":{"name_en":"Language","value":"English"}}}}`, id, isbn)
}

func TestLibgenAccessLookupSearchesISBNFirstAndReturnsOnlyPDFAndEPUB(t *testing.T) {
	var requests []string
	client := fakeClient(t, func(request *http.Request) string {
		requests = append(requests, request.URL.Path+"?"+request.URL.RawQuery)
		switch request.URL.Path {
		case "/index.php":
			if request.URL.Query().Get("req") != exactISBN {
				t.Errorf("first search = %q, want ISBN lookup", request.URL.Query().Get("req"))
			}
			return `<table>` +
				libgenRow("1", "0123456789abcdef0123456789abcdef", "Biology", "Ada Author", "2022", "2.5 MB", "pdf") +
				libgenRow("2", "1123456789abcdef0123456789abcdef", "Biology", "Ada Author", "2022", "1.5 MB", "epub") +
				libgenRow("3", "2123456789abcdef0123456789abcdef", "Biology", "Ada Author", "2022", "1 MB", "mobi") + `</table>`
		case "/json.php":
			switch request.URL.Query().Get("object") {
			case "f":
				return `{"1":{"md5":"0123456789abcdef0123456789abcdef","filesize":"2.5 MB","extension":"pdf","editions":{"0":{"e_id":"11"}}},"2":{"md5":"1123456789abcdef0123456789abcdef","filesize":"1.5 MB","extension":"epub","editions":{"0":{"e_id":"22"}}},"3":{"md5":"2123456789abcdef0123456789abcdef","filesize":"1 MB","extension":"mobi","editions":{"0":{"e_id":"33"}}}}`
			case "e":
				return `{"11":{"title":"Biology","author":"Ada Author","year":"2022","add":{"ISBN":{"name_en":"ISBN","value":"9780123456789"}}},"22":{"title":"Biology","author":"Ada Author","year":"2022","add":{"ISBN":{"name_en":"ISBN","value":"9780123456789"}}},"33":{"title":"Biology","author":"Ada Author","year":"2022","add":{"ISBN":{"name_en":"ISBN","value":"9780123456789"}}}}`
			}
		}
		t.Errorf("unexpected URL %s", request.URL)
		return `{}`
	})
	provider := NewLibgenAccessProvider(client, "https://libgen.li")
	options, err := provider.FindAccessOptions(context.Background(), books.AccessOptionsRequest{
		Title: "Biology", Authors: []string{"Ada Author"}, ISBNs: []string{exactISBN},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(options) != 2 {
		t.Fatalf("got %d options, want PDF and EPUB only: %#v", len(options), options)
	}
	if options[0].Format != "epub" || options[1].Format != "pdf" {
		t.Errorf("formats = %q, %q; want sorted EPUB and PDF", options[0].Format, options[1].Format)
	}
	for _, option := range options {
		if option.MatchType != "isbn" || option.RightsStatus != "unverified" || option.ISBNs[0] != exactISBN {
			t.Errorf("option missing exact-match metadata: %#v", option)
		}
		parsed, parseErr := url.Parse(option.URL)
		if parseErr != nil || parsed.Hostname() != "libgen.li" || parsed.Path != "/ads.php" {
			t.Errorf("unexpected generated URL %q", option.URL)
		}
	}
	if len(requests) != 3 || !strings.HasPrefix(requests[0], "/index.php?") || !strings.Contains(requests[0], "req=9780123456789") {
		t.Errorf("requests = %v, want ISBN search followed by file and edition metadata", requests)
	}
}

func TestLibgenFallsBackToTitleAndAuthorWhenISBNDoesNotMatch(t *testing.T) {
	var searchTerms []string
	client := fakeClient(t, func(request *http.Request) string {
		switch request.URL.Path {
		case "/index.php":
			term := request.URL.Query().Get("req")
			searchTerms = append(searchTerms, term)
			if term == exactISBN {
				return `<table>` + libgenRow("1", "0123456789abcdef0123456789abcdef", "Different title", "Other Author", "2018", "2 MB", "pdf") + `</table>`
			}
			if term != "Biology Ada Author" {
				t.Errorf("fallback query = %q", term)
			}
			return `<table>` + libgenRow("2", "1123456789abcdef0123456789abcdef", "Biology", "Ada Author", "2022", "3 MB", "epub") + `</table>`
		case "/json.php":
			switch request.URL.Query().Get("object") {
			case "f":
				id := request.URL.Query().Get("ids")
				if id == "1" {
					return libgenFileJSON("1", "0123456789abcdef0123456789abcdef", "pdf", "11")
				}
				return libgenFileJSON("2", "1123456789abcdef0123456789abcdef", "epub", "22")
			case "e":
				if strings.Contains(request.URL.Query().Get("ids"), "11") {
					return libgenEditionJSON("11", "1111111111111")
				}
				return libgenEditionJSON("22", "9789876543210")
			}
		}
		return `{}`
	})
	provider := NewLibgenAccessProvider(client, "https://libgen.li")
	options, err := provider.FindAccessOptions(context.Background(), books.AccessOptionsRequest{
		Title: "Biology", Authors: []string{"Ada Author"}, ISBNs: []string{exactISBN},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(searchTerms) != 2 || searchTerms[0] != exactISBN || searchTerms[1] != "Biology Ada Author" {
		t.Fatalf("search terms = %v, want ISBN then title and author", searchTerms)
	}
	if len(options) != 1 || options[0].MatchType != "title_author" || options[0].Format != "epub" {
		t.Fatalf("fallback options = %#v", options)
	}
}

func TestLibgenAllowsTitleOnlySearchWithoutAuthorOrISBN(t *testing.T) {
	client := fakeClient(t, func(request *http.Request) string {
		if request.URL.Path == "/index.php" {
			if request.URL.Query().Get("req") != "Biology" {
				t.Errorf("query = %q, want title only", request.URL.Query().Get("req"))
			}
			return `<table>` + libgenRow("1", "0123456789abcdef0123456789abcdef", "Biology", "Ada Author", "2022", "2 MB", "pdf") + `</table>`
		}
		if request.URL.Query().Get("object") == "f" {
			return libgenFileJSON("1", "0123456789abcdef0123456789abcdef", "pdf", "11")
		}
		return libgenEditionJSON("11", "9780123456789")
	})
	options, err := NewLibgenAccessProvider(client, "https://libgen.li").FindAccessOptions(context.Background(), books.AccessOptionsRequest{Title: "Biology"})
	if err != nil {
		t.Fatal(err)
	}
	if len(options) != 1 || options[0].MatchType != "title" {
		t.Fatalf("title-only options = %#v", options)
	}
}

func TestLibgenEmptySearchReturnsNoOptions(t *testing.T) {
	provider := NewLibgenAccessProvider(fakeClient(t, func(*http.Request) string { return `<html>No records</html>` }), "https://libgen.li")
	options, err := provider.FindAccessOptions(context.Background(), books.AccessOptionsRequest{Title: "Missing book"})
	if err != nil {
		t.Fatal(err)
	}
	if len(options) != 0 {
		t.Fatalf("options = %#v, want empty", options)
	}
}

func TestLibgenMalformedResponsesFailSafely(t *testing.T) {
	t.Run("malformed JSON", func(t *testing.T) {
		client := fakeClient(t, func(request *http.Request) string {
			if request.URL.Path == "/index.php" {
				return `<table>` + libgenRow("1", "0123456789abcdef0123456789abcdef", "Biology", "Ada Author", "2022", "2 MB", "pdf") + `</table>`
			}
			return `not-json`
		})
		_, err := NewLibgenAccessProvider(client, "https://libgen.li").FindAccessOptions(context.Background(), books.AccessOptionsRequest{Title: "Biology"})
		if err == nil {
			t.Fatal("malformed mirror JSON was accepted")
		}
	})
	t.Run("placeholder HTML", func(t *testing.T) {
		client := fakeClient(t, func(*http.Request) string { return `<html>Welcome to nginx!</html>` })
		_, err := NewLibgenAccessProvider(client, "https://libgen.li").FindAccessOptions(context.Background(), books.AccessOptionsRequest{Title: "Biology"})
		if err == nil {
			t.Fatal("mirror placeholder page was accepted")
		}
	})
}

func TestLibgenRequestTimeoutIsHonored(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := NewLibgenAccessProvider(client, "https://libgen.li").FindAccessOptions(ctx, books.AccessOptionsRequest{Title: "Biology"})
	if err == nil {
		t.Fatal("timed out mirror request returned no error")
	}
}

func TestLibgenRejectsUntrustedConfiguredMirror(t *testing.T) {
	provider := NewLibgenAccessProvider(fakeClient(t, func(request *http.Request) string {
		if request.URL.Hostname() != "libgen.li" {
			t.Errorf("request escaped mirror family: %s", request.URL)
		}
		return `<html>No records</html>`
	}), "https://attacker.example")
	if _, err := provider.FindAccessOptions(context.Background(), books.AccessOptionsRequest{Title: "Biology"}); err != nil {
		t.Fatal(err)
	}
}

func TestGutendexTypedAccessOptionsKeepOnlySecurePDFAndEPUB(t *testing.T) {
	options := formatAccessOptions(map[string]string{
		"application/pdf":                 "https://www.gutenberg.org/cache/epub/42/pg42.pdf",
		"application/epub+zip":            "https://www.gutenberg.org/cache/epub/42/pg42.epub",
		"application/x-mobipocket-ebook":  "https://www.gutenberg.org/ebooks/42.kindle.images",
		"application/pdf; charset=binary": "https://evil.example/book.pdf",
	}, books.Book{Title: "Biology", Authors: []string{"Ada Author"}})
	if len(options) != 2 {
		t.Fatalf("typed formats = %#v; want only PDF and EPUB", options)
	}
	for _, option := range options {
		if (option.Format != "pdf" && option.Format != "epub") || option.Provider != "gutendex" || option.RightsStatus != "public_domain" {
			t.Errorf("unexpected typed format: %#v", option)
		}
	}
}
