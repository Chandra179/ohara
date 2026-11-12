package books

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type accessOptionsStub struct {
	options []AccessOption
	request AccessOptionsRequest
	err     error
	ctxDone bool
}

func (s *accessOptionsStub) FindAccessOptions(ctx context.Context, request AccessOptionsRequest) ([]AccessOption, error) {
	s.request = request
	select {
	case <-ctx.Done():
		s.ctxDone = true
		return nil, ctx.Err()
	default:
	}
	if s.err != nil {
		return nil, s.err
	}
	return s.options, nil
}

func TestHandleAccessOptionsValidatesInputAndFiltersSourceURLs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	provider := &accessOptionsStub{options: []AccessOption{
		{Provider: "libgen", Format: "pdf", URL: "https://libgen.li/ads.php?md5=0123456789abcdef0123456789abcdef"},
		{Provider: "libgen", Format: "mobi", URL: "https://libgen.li/ads.php?md5=0123456789abcdef0123456789abcdef"},
		{Provider: "libgen", Format: "epub", URL: "https://attacker.example/ads.php?md5=0123456789abcdef0123456789abcdef"},
		{Provider: "gutendex", Format: "pdf", URL: "https://www.gutenberg.org/book.pdf"},
		{Provider: "libgen", Format: "epub", URL: "http://libgen.li/ads.php?md5=0123456789abcdef0123456789abcdef"},
	}}
	deps := NewDependencies(&DependenciesConfig{AccessOptionsProvider: provider})
	engine := gin.New()
	engine.POST("/books/access-options", deps.HandleAccessOptions)
	request := httptest.NewRequest(http.MethodPost, "/books/access-options", strings.NewReader(`{"title":" Biology ","authors":[" Ada Author "],"isbns":[" 9780123456789 "]}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
	if provider.request.Title != "Biology" || provider.request.Authors[0] != "Ada Author" || provider.request.ISBNs[0] != "9780123456789" {
		t.Fatalf("provider received unnormalized request: %#v", provider.request)
	}
	var payload AccessOptionsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Options) != 1 || payload.Options[0].Provider != "libgen" || payload.Options[0].Format != "pdf" {
		t.Fatalf("unsafe options were returned: %#v", payload.Options)
	}
}

func TestHandleAccessOptionsRejectsMalformedInput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	provider := &accessOptionsStub{}
	deps := NewDependencies(&DependenciesConfig{AccessOptionsProvider: provider})
	engine := gin.New()
	engine.POST("/books/access-options", deps.HandleAccessOptions)
	for _, body := range []string{
		`{"title":"  "}`,
		`not-json`,
		`{"title":"Biology","authors":["` + strings.Repeat("a", MaxParamLength+1) + `"]}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "/books/access-options", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("body length %d: status = %d, want 400", len(body), response.Code)
		}
	}
}

func TestHandleAccessOptionsAppliesSearchTimeout(t *testing.T) {
	gin.SetMode(gin.TestMode)
	provider := &accessOptionsStub{err: context.DeadlineExceeded}
	deps := NewDependencies(&DependenciesConfig{AccessOptionsProvider: provider, SearchTimeout: time.Nanosecond})
	engine := gin.New()
	engine.POST("/books/access-options", deps.HandleAccessOptions)
	request := httptest.NewRequest(http.MethodPost, "/books/access-options", strings.NewReader(`{"title":"Biology"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
	if !provider.ctxDone {
		t.Fatal("provider context was not already expired")
	}
}

func TestAllowedAccessOptionRejectsUnsafeURLsAndFormats(t *testing.T) {
	valid := AccessOption{Provider: "libgen", Format: "epub", URL: "https://libgen.vg/ads.php?md5=0123456789abcdef0123456789abcdef"}
	if !allowedAccessOption(valid) {
		t.Fatal("valid mirror option was rejected")
	}
	for _, option := range []AccessOption{
		{Provider: "libgen", Format: "mobi", URL: valid.URL},
		{Provider: "libgen", Format: "pdf", URL: "https://libgen.li.evil.test/ads.php?md5=0123456789abcdef0123456789abcdef"},
		{Provider: "libgen", Format: "pdf", URL: "https://user@libgen.li/ads.php?md5=0123456789abcdef0123456789abcdef"},
		{Provider: "libgen", Format: "pdf", URL: "https://libgen.li:443/ads.php?md5=0123456789abcdef0123456789abcdef"},
		{Provider: "libgen", Format: "pdf", URL: "https://libgen.li/file.php?md5=0123456789abcdef0123456789abcdef"},
		{Provider: "gutendex", Format: "pdf", URL: "https://www.gutenberg.org/book.pdf"},
	} {
		if allowedAccessOption(option) {
			t.Errorf("unsafe option was allowed: %#v", option)
		}
	}
}
