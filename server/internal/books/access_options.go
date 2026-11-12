package books

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	maxAccessOptionAuthors = 10
	maxAccessOptionISBNs   = 20
)

func (d *dependencies) HandleAccessOptions(c *gin.Context) {
	if d.accessOptionsProvider == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "format lookup is unavailable"})
		return
	}
	var request AccessOptionsRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	request.Title = strings.TrimSpace(request.Title)
	if request.Title == "" || len(request.Title) > MaxParamLength {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("title must contain 1 to %d characters", MaxParamLength)})
		return
	}
	if len(request.Authors) > maxAccessOptionAuthors || len(request.ISBNs) > maxAccessOptionISBNs {
		c.JSON(http.StatusBadRequest, gin.H{"error": "too many authors or ISBNs"})
		return
	}
	trimmedAuthors := make([]string, 0, len(request.Authors))
	for _, author := range request.Authors {
		author = strings.TrimSpace(author)
		if len(author) > MaxParamLength {
			c.JSON(http.StatusBadRequest, gin.H{"error": "author value is too long"})
			return
		}
		if author != "" {
			trimmedAuthors = append(trimmedAuthors, author)
		}
	}
	request.Authors = trimmedAuthors
	for i, isbn := range request.ISBNs {
		request.ISBNs[i] = strings.TrimSpace(isbn)
		if len(request.ISBNs[i]) > 20 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "ISBN value is too long"})
			return
		}
	}

	ctx := c.Request.Context()
	if d.searchTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.searchTimeout)
		defer cancel()
	}
	options, err := d.accessOptionsProvider.FindAccessOptions(ctx, request)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "format lookup failed"})
		return
	}
	filtered := make([]AccessOption, 0, len(options))
	for _, option := range options {
		if !allowedAccessOption(option) {
			continue
		}
		filtered = append(filtered, option)
	}
	c.JSON(http.StatusOK, AccessOptionsResponse{Options: filtered})
}

func allowedAccessOption(option AccessOption) bool {
	if option.Provider != "libgen" || (option.Format != "pdf" && option.Format != "epub") {
		return false
	}
	parsed, err := url.Parse(option.URL)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" || parsed.Fragment != "" || parsed.RawQuery == "" {
		return false
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "libgen.li", "libgen.vg", "libgen.la", "libgen.bz", "libgen.gl":
		query := parsed.Query()
		md5 := parsed.Query().Get("md5")
		decoded, decodeErr := hex.DecodeString(md5)
		return parsed.Path == "/ads.php" && len(query) == 1 && len(query["md5"]) == 1 && decodeErr == nil && len(decoded) == 16
	default:
		return false
	}
}
