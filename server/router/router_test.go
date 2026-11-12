package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAccessOptionsRouteUsesTheAPIGroupRateLimiter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limitCalls := 0
	router := NewDependencies(&DependenciesConfig{
		RateLimit: func(c *gin.Context) {
			limitCalls++
			c.Next()
		},
		BookAccessOptions: func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"options": []string{}})
		},
	}).New()
	request := httptest.NewRequest(http.MethodPost, "/books/access-options", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
	if limitCalls != 1 {
		t.Fatalf("rate limiter calls = %d, want 1", limitCalls)
	}
}

func TestSearchStreamRouteUsesTheAPIGroupRateLimiter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limitCalls := 0
	router := NewDependencies(&DependenciesConfig{
		RateLimit: func(c *gin.Context) {
			limitCalls++
			c.Next()
		},
		BookSearchStream: func(c *gin.Context) {
			c.Data(http.StatusOK, "text/event-stream", []byte("event: complete\ndata: {}\n\n"))
		},
	}).New()
	request := httptest.NewRequest(http.MethodGet, "/books/search/stream?genre=psychology", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "event: complete") {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
	if limitCalls != 1 {
		t.Fatalf("rate limiter calls = %d, want 1", limitCalls)
	}
}
