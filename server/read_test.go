package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/newscope/pkg/config"
	"github.com/umputun/newscope/pkg/domain"
	"github.com/umputun/newscope/pkg/repository"
	"github.com/umputun/newscope/server/mocks"
)

func readTestConfig(pageSize int) *mocks.ConfigProviderMock {
	return &mocks.ConfigProviderMock{
		GetServerConfigFunc: func() (string, time.Duration) { return ":8080", 30 * time.Second },
		GetFullConfigFunc: func() *config.Config {
			return &config.Config{
				Server: struct {
					Listen   string        `yaml:"listen" json:"listen" jsonschema:"default=:8080,description=HTTP server listen address"`
					Timeout  time.Duration `yaml:"timeout" json:"timeout" jsonschema:"default=30s,description=HTTP server timeout"`
					PageSize int           `yaml:"page_size" json:"page_size" jsonschema:"default=50,minimum=1,description=Articles per page for pagination"`
					BaseURL  string        `yaml:"base_url" json:"base_url" jsonschema:"default=http://localhost:8080,description=Base URL for RSS feeds and external links"`
				}{
					Listen:   ":8080",
					Timeout:  30 * time.Second,
					PageSize: pageSize,
					BaseURL:  "http://localhost:8080",
				},
			}
		},
	}
}

func TestServer_ReadStatusHandlers(t *testing.T) {
	readState := map[int64]bool{}
	var calls []struct {
		id   int64
		read bool
	}
	database := &mocks.DatabaseMock{
		MarkItemReadFunc: func(_ context.Context, id int64, read bool) error {
			if id == 999 {
				return repository.ErrItemNotFound
			}
			calls = append(calls, struct {
				id   int64
				read bool
			}{id, read})
			readState[id] = read
			return nil
		},
		GetClassifiedItemFunc: func(_ context.Context, id int64) (*domain.ClassifiedItem, error) {
			var readAt *time.Time
			if readState[id] {
				now := time.Now()
				readAt = &now
			}
			return &domain.ClassifiedItem{
				Item:           &domain.Item{ID: id, Title: "Read Test", Link: "https://example.com", Published: time.Now(), ReadAt: readAt},
				FeedName:       "Test Feed",
				Classification: &domain.Classification{Score: 8, Topics: []string{"tech"}},
			}, nil
		},
	}
	srv := testServer(t, readTestConfig(50), database, &mocks.SchedulerMock{})

	t.Run("mark read non-HTMX", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/articles/12/read", http.NoBody)
		req.SetPathValue("id", "12")
		w := httptest.NewRecorder()
		srv.markReadHandler(w, req)
		assert.Equal(t, http.StatusNoContent, w.Code)
		require.Len(t, calls, 1)
		assert.Equal(t, int64(12), calls[0].id)
		assert.True(t, calls[0].read)
	})

	t.Run("mark read HTMX returns read card", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/articles/13/read", http.NoBody)
		req.SetPathValue("id", "13")
		req.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		srv.markReadHandler(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
		body := w.Body.String()
		assert.Contains(t, body, `class="article-card read"`)
		assert.Contains(t, body, `hx-delete="/api/v1/articles/13/read"`)
		assert.Contains(t, body, "✓ Read")
		assert.NotContains(t, body, `hx-post="/api/v1/articles/13/read"`)
	})

	t.Run("mark unread HTMX returns unread card", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/articles/13/read", http.NoBody)
		req.SetPathValue("id", "13")
		req.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		srv.unmarkReadHandler(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
		body := w.Body.String()
		assert.NotContains(t, body, `class="article-card read"`)
		assert.Contains(t, body, `hx-post="/api/v1/articles/13/read"`)
		assert.Contains(t, body, "✓ Mark Read")
	})

	t.Run("invalid id", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/articles/bad/read", http.NoBody)
		req.SetPathValue("id", "bad")
		w := httptest.NewRecorder()
		srv.markReadHandler(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("not found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/articles/999/read", http.NoBody)
		req.SetPathValue("id", "999")
		w := httptest.NewRecorder()
		srv.markReadHandler(w, req)
		assert.Equal(t, http.StatusNotFound, w.Code)
	})
}

func TestServer_MarkAllReadHandler(t *testing.T) {
	var got *domain.ItemFilter
	database := &mocks.DatabaseMock{
		MarkAllReadFunc: func(_ context.Context, filter *domain.ItemFilter) (int64, error) {
			got = filter
			return 4, nil
		},
	}
	srv := testServer(t, readTestConfig(50), database, &mocks.SchedulerMock{})

	form := url.Values{}
	form.Set("score", "7.5")
	form.Set("topic", "tech")
	form.Set("feed", "Feed A")
	form.Set("liked", "on")
	form.Set("before", "2024-01-02 03:04:05")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/articles/read-all", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	srv.markAllReadHandler(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, got)
	assert.InDelta(t, 7.5, got.MinScore, 0.001)
	assert.Equal(t, "tech", got.Topic)
	assert.Equal(t, "Feed A", got.FeedName)
	assert.True(t, got.ShowLikedOnly)
	require.NotNil(t, got.ClassifiedBefore)
	assert.Equal(t, "2024-01-02 03:04:05", got.ClassifiedBefore.UTC().Format(repository.SQLiteDateFormat))

	var response map[string]int64
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, int64(4), response["marked"])

	t.Run("invalid score", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/articles/read-all", strings.NewReader("score=11"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		srv.markAllReadHandler(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("invalid before", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/articles/read-all", strings.NewReader("before=not-a-date"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		srv.markAllReadHandler(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
}

func TestServer_ArticlesHideReadAndCursor(t *testing.T) {
	var lastReq domain.ArticlesRequest
	now := time.Now()
	var articles []domain.ClassifiedItem
	for i := 0; i < 3; i++ {
		article := domain.ClassifiedItem{
			Item:           &domain.Item{ID: int64(11 - i), Title: "Article " + string(rune('A'+i)), Link: "https://example.com/" + string(rune('a'+i)), Published: now.Add(-time.Duration(i) * time.Hour)},
			FeedName:       "Feed A",
			Classification: &domain.Classification{Score: 8, Topics: []string{"tech"}},
		}
		if i == 0 {
			article.ReadAt = &now
		}
		articles = append(articles, article)
	}
	database := &mocks.DatabaseMock{
		GetClassifiedItemsWithFiltersFunc: func(_ context.Context, req domain.ArticlesRequest) ([]domain.ClassifiedItem, error) {
			lastReq = req
			return articles, nil
		},
		GetClassifiedItemsCountFunc: func(_ context.Context, req domain.ArticlesRequest) (int, error) {
			return 5, nil
		},
		GetTopicsFilteredFunc:  func(context.Context, float64) ([]string, error) { return []string{"tech"}, nil },
		GetActiveFeedNamesFunc: func(context.Context, float64) ([]string, error) { return []string{"Feed A"}, nil },
	}
	srv := testServer(t, readTestConfig(2), database, &mocks.SchedulerMock{})

	req := httptest.NewRequest(http.MethodGet, "/articles?score=7&topic=tech&sort=score&hide_read=on", http.NoBody)
	w := httptest.NewRecorder()
	srv.articlesHandler(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()

	assert.True(t, lastReq.HideRead)
	assert.Equal(t, 3, lastReq.Limit) // page size + 1
	assert.Equal(t, "score", lastReq.SortBy)

	// only two cards are rendered even though three were fetched
	assert.Contains(t, body, "Article A")
	assert.Contains(t, body, "Article B")
	assert.NotContains(t, body, "Article C")
	// read card exposes unread toggle and dim class
	assert.Contains(t, body, `class="article-card read"`)
	assert.Contains(t, body, `hx-delete="/api/v1/articles/11/read"`)
	// toggle is active and mark-all-read carries the server-rendered filters
	assert.Contains(t, body, `id="hide-read-toggle"`)
	assert.Contains(t, body, `data-score="7"`)
	assert.Contains(t, body, `data-topic="tech"`)
	assert.Contains(t, body, `data-sort="score"`)
	assert.Contains(t, body, `data-hide-read="true"`)
	assert.Contains(t, body, `data-before="`)
	assert.Contains(t, body, `id="mark-all-read"`)
	// next page starts after the last rendered article and preserves filters
	assert.Contains(t, body, "after=10")
	assert.Contains(t, body, "hide_read=on")
	assert.Contains(t, body, "topic=tech")

	t.Run("HTMX response updates control out of band", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/articles?hide_read=on", http.NoBody)
		req.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		srv.articlesHandler(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		body := w.Body.String()
		assert.Contains(t, body, `id="hide-read-control" hx-swap-oob="true"`)
		assert.Contains(t, body, `data-hide-read="true"`)
		assert.True(t, lastReq.HideRead)
	})

	t.Run("next page uses cursor", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/articles?score=7&topic=tech&sort=score&hide_read=on&after=10", http.NoBody)
		req.Header.Set("HX-Request", "true")
		w := httptest.NewRecorder()
		srv.articlesHandler(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, int64(10), lastReq.AfterID)
		assert.True(t, lastReq.HideRead)
		assert.Contains(t, w.Body.String(), "before=11")
	})

	t.Run("liked view ignores hide read", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/articles?liked=on&hide_read=on", http.NoBody)
		w := httptest.NewRecorder()
		srv.articlesHandler(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		assert.False(t, lastReq.HideRead)
		assert.True(t, lastReq.ShowLikedOnly)
		assert.NotContains(t, w.Body.String(), `id="hide-read-toggle"`)
	})

	t.Run("search ignores hide read", func(t *testing.T) {
		var searchReq domain.ArticlesRequest
		database.SearchItemsFunc = func(_ context.Context, _ string, req domain.ArticlesRequest) ([]domain.ClassifiedItem, error) {
			searchReq = req
			return articles[:1], nil
		}
		database.GetSearchItemsCountFunc = func(context.Context, string, domain.ArticlesRequest) (int, error) { return 1, nil }
		req := httptest.NewRequest(http.MethodGet, "/search?q=Article&hide_read=on", http.NoBody)
		w := httptest.NewRecorder()
		srv.searchHandler(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		assert.False(t, searchReq.HideRead)
		assert.NotContains(t, w.Body.String(), `id="hide-read-toggle"`)
	})
}
