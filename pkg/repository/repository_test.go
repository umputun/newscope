package repository

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/newscope/pkg/domain"
)

func TestRepositories_Integration(t *testing.T) {
	// setup test database
	cfg := Config{
		DSN:             ":memory:",
		MaxOpenConns:    1,
		MaxIdleConns:    1,
		ConnMaxLifetime: 30 * time.Second,
	}

	repos, err := NewRepositories(context.Background(), cfg)
	require.NoError(t, err)
	defer func() {
		assert.NoError(t, repos.Close())
	}()

	// test ping
	require.NoError(t, repos.Ping(context.Background()))

	// test feed operations
	t.Run("feed operations", func(t *testing.T) {
		testFeed := &domain.Feed{
			URL:           "https://example.com/feed.xml",
			Title:         "Test Feed",
			Description:   "A test feed",
			FetchInterval: 3600,
			Enabled:       true,
		}

		// create feed
		err := repos.Feed.CreateFeed(context.Background(), testFeed)
		require.NoError(t, err)
		assert.NotZero(t, testFeed.ID)

		// get feed
		retrievedFeed, err := repos.Feed.GetFeed(context.Background(), testFeed.ID)
		require.NoError(t, err)
		assert.Equal(t, testFeed.URL, retrievedFeed.URL)
		assert.Equal(t, testFeed.Title, retrievedFeed.Title)

		// get all feeds
		feeds, err := repos.Feed.GetFeeds(context.Background(), false)
		require.NoError(t, err)
		assert.Len(t, feeds, 1)
		assert.Equal(t, testFeed.ID, feeds[0].ID)

		// update feed status
		err = repos.Feed.UpdateFeedStatus(context.Background(), testFeed.ID, false)
		require.NoError(t, err)

		// verify status update
		updatedFeed, err := repos.Feed.GetFeed(context.Background(), testFeed.ID)
		require.NoError(t, err)
		assert.False(t, updatedFeed.Enabled)

		// test item operations with the feed
		testItem := &domain.Item{
			FeedID:      testFeed.ID,
			GUID:        "test-guid-1",
			Title:       "Test Item",
			Link:        "https://example.com/item1",
			Description: "Test item description",
			Content:     "Test content",
			Author:      "Test Author",
			Published:   time.Now(),
		}

		// create item
		err = repos.Item.CreateItem(context.Background(), testItem)
		require.NoError(t, err)
		assert.NotZero(t, testItem.ID)

		// check item exists
		exists, err := repos.Item.ItemExists(context.Background(), testFeed.ID, testItem.GUID)
		require.NoError(t, err)
		assert.True(t, exists)

		// get item
		retrievedItem, err := repos.Item.GetItem(context.Background(), testItem.ID)
		require.NoError(t, err)
		assert.Equal(t, testItem.Title, retrievedItem.Title)
		assert.Equal(t, testItem.GUID, retrievedItem.GUID)

		// test classification operations
		classification := &domain.Classification{
			GUID:        testItem.GUID,
			Score:       8.5,
			Explanation: "Test classification",
			Topics:      []string{"tech", "news"},
			Summary:     "Test summary",
		}

		// update item with classification
		err = repos.Item.UpdateItemClassification(context.Background(), testItem.ID, classification)
		require.NoError(t, err)

		// test settings
		err = repos.Setting.SetSetting(context.Background(), "test_key", "test_value")
		require.NoError(t, err)

		value, err := repos.Setting.GetSetting(context.Background(), "test_key")
		require.NoError(t, err)
		assert.Equal(t, "test_value", value)

		// delete feed (should cascade to items)
		err = repos.Feed.DeleteFeed(context.Background(), testFeed.ID)
		require.NoError(t, err)

		// verify feed is deleted
		_, err = repos.Feed.GetFeed(context.Background(), testFeed.ID)
		assert.Error(t, err)
	})
}

func TestNewRepositories_InvalidDSN(t *testing.T) {
	cfg := Config{
		DSN: "invalid://database/url",
	}

	_, err := NewRepositories(context.Background(), cfg)
	assert.Error(t, err)
}

func TestNewRepositories_BusyTimeoutOnEveryConnection(t *testing.T) {
	tests := []struct {
		name string
		dsn  string
		want int
	}{
		{name: "plain path", dsn: filepath.Join(t.TempDir(), "plain.db"), want: 5000},
		{name: "file uri with params", dsn: "file:" + filepath.Join(t.TempDir(), "uri.db") + "?mode=rwc&_txlock=immediate", want: 5000},
		{name: "timeout set in dsn", dsn: "file:" + filepath.Join(t.TempDir(), "set.db") + "?_busy_timeout=10000", want: 10000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repos, err := NewRepositories(t.Context(), Config{DSN: tt.dsn, MaxOpenConns: 3, MaxIdleConns: 3})
			require.NoError(t, err)
			t.Cleanup(func() { _ = repos.Close() })

			for i := range 3 {
				conn, err := repos.DB.Connx(t.Context())
				require.NoError(t, err)
				t.Cleanup(func() { _ = conn.Close() })

				var timeout int
				require.NoError(t, conn.GetContext(t.Context(), &timeout, "PRAGMA busy_timeout"))
				assert.Equal(t, tt.want, timeout, "connection %d", i)
			}
		})
	}
}

func TestNewRepositories_FeedDeleteCascadesOnEveryConnection(t *testing.T) {
	repos, err := NewRepositories(t.Context(), Config{DSN: filepath.Join(t.TempDir(), "a.db"), MaxOpenConns: 3, MaxIdleConns: 3})
	require.NoError(t, err)
	t.Cleanup(func() { _ = repos.Close() })

	for i := range 3 {
		feed := &domain.Feed{URL: fmt.Sprintf("https://example.com/%d", i), Title: "feed", Enabled: true}
		require.NoError(t, repos.Feed.CreateFeed(t.Context(), feed))
		item := &domain.Item{FeedID: feed.ID, GUID: "guid", Title: "title", Link: feed.URL + "/item"}
		require.NoError(t, repos.Item.CreateItem(t.Context(), item))
		require.NoError(t, repos.Feed.DeleteFeed(t.Context(), feed.ID))

		var count int
		require.NoError(t, repos.DB.GetContext(t.Context(), &count, "SELECT COUNT(*) FROM items"))
		assert.Zero(t, count, "connection %d", i)

		conn, err := repos.DB.Connx(t.Context())
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
	}
}

func TestNewRepositories_SearchIndexUpdatedOnTextChangeOnly(t *testing.T) {
	oldTrigger := `DROP TRIGGER items_fts_update;
		CREATE TRIGGER items_fts_update AFTER UPDATE ON items BEGIN
			INSERT OR REPLACE INTO items_fts(rowid, title, description, content, extracted_content, summary)
			VALUES (new.id, new.title, new.description, new.content, new.extracted_content, new.summary);
		END;`

	tests := []struct {
		name  string
		setup string
	}{
		{name: "new database"},
		{name: "database with trigger on every update", setup: oldTrigger},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{DSN: filepath.Join(t.TempDir(), "a.db")}
			repos, err := NewRepositories(t.Context(), cfg)
			require.NoError(t, err)
			_, err = repos.DB.ExecContext(t.Context(), tt.setup)
			require.NoError(t, err)
			require.NoError(t, repos.Close())

			repos, err = NewRepositories(t.Context(), cfg)
			require.NoError(t, err)
			t.Cleanup(func() { _ = repos.Close() })

			feed := createTestFeed(t, repos, "feed")
			item := &domain.Item{FeedID: feed.ID, GUID: "guid", Title: "title", Link: "https://example.com/item"}
			require.NoError(t, repos.Item.CreateItem(t.Context(), item))
			classification := &domain.Classification{GUID: "guid", Score: 5, Summary: "platypus"}
			require.NoError(t, repos.Item.UpdateItemClassification(t.Context(), item.ID, classification))

			found, err := repos.Classification.SearchItems(t.Context(), `"platypus"`, &domain.ItemFilter{Limit: 10})
			require.NoError(t, err)
			assert.Len(t, found, 1)

			indexState := func() (state string) {
				query := "SELECT group_concat(id || ':' || hex(block)) FROM items_fts_data"
				require.NoError(t, repos.DB.GetContext(t.Context(), &state, query))
				return state
			}
			before := indexState()
			feedback := &domain.Feedback{Type: domain.FeedbackLike}
			require.NoError(t, repos.Classification.UpdateItemFeedback(t.Context(), item.ID, feedback))
			assert.Equal(t, before, indexState())
		})
	}
}

func TestRepositories_Close(t *testing.T) {
	cfg := Config{
		DSN:             ":memory:",
		MaxOpenConns:    1,
		MaxIdleConns:    1,
		ConnMaxLifetime: 30 * time.Second,
	}

	repos, err := NewRepositories(context.Background(), cfg)
	require.NoError(t, err)

	// close should not error
	assert.NoError(t, repos.Close())

	// second close should not error
	assert.NoError(t, repos.Close())
}

func TestCriticalError(t *testing.T) {
	originalErr := fmt.Errorf("test error message")
	critErr := &criticalError{err: originalErr}

	assert.Equal(t, "test error message", critErr.Error())
	assert.Equal(t, originalErr.Error(), critErr.Error())
}

func TestIsLockError(t *testing.T) {
	t.Run("nil error", func(t *testing.T) {
		assert.False(t, isLockError(nil))
	})

	t.Run("sqlite busy error", func(t *testing.T) {
		err := fmt.Errorf("SQLITE_BUSY: database is busy")
		assert.True(t, isLockError(err))
	})

	t.Run("database locked error", func(t *testing.T) {
		err := fmt.Errorf("database is locked")
		assert.True(t, isLockError(err))
	})

	t.Run("table locked error", func(t *testing.T) {
		err := fmt.Errorf("database table is locked")
		assert.True(t, isLockError(err))
	})

	t.Run("non-lock error", func(t *testing.T) {
		err := fmt.Errorf("syntax error")
		assert.False(t, isLockError(err))
	})

	t.Run("empty error message", func(t *testing.T) {
		err := fmt.Errorf("")
		assert.False(t, isLockError(err))
	})
}

func TestClassificationSQL_Value(t *testing.T) {
	t.Run("nil classification", func(t *testing.T) {
		var c classificationSQL
		value, err := c.Value()
		require.NoError(t, err)
		assert.Equal(t, "[]", value)
	})

	t.Run("empty classification", func(t *testing.T) {
		c := classificationSQL{}
		value, err := c.Value()
		require.NoError(t, err)
		expectedJSON := "[]"
		assert.JSONEq(t, expectedJSON, string(value.([]byte)))
	})

	t.Run("non-empty classification", func(t *testing.T) {
		c := classificationSQL{"topic1", "topic2", "topic3"}
		value, err := c.Value()
		require.NoError(t, err)
		expectedJSON := `["topic1","topic2","topic3"]`
		assert.JSONEq(t, expectedJSON, string(value.([]byte)))
	})

	t.Run("single topic classification", func(t *testing.T) {
		c := classificationSQL{"single-topic"}
		value, err := c.Value()
		require.NoError(t, err)
		expectedJSON := `["single-topic"]`
		assert.JSONEq(t, expectedJSON, string(value.([]byte)))
	})
}

// setupTestDB creates an in-memory database for testing
func setupTestDB(t *testing.T) (repos *Repositories, cleanup func()) {
	cfg := Config{
		DSN:             ":memory:",
		MaxOpenConns:    1,
		MaxIdleConns:    1,
		ConnMaxLifetime: 30 * time.Second,
	}

	repos, err := NewRepositories(context.Background(), cfg)
	require.NoError(t, err)

	cleanup = func() {
		assert.NoError(t, repos.Close())
	}

	return repos, cleanup
}

// createTestFeed creates a test feed and stores it in the database
func createTestFeed(t *testing.T, repos *Repositories, title string) *domain.Feed {
	feed := &domain.Feed{
		URL:           "https://example.com/" + title + ".xml",
		Title:         title,
		Description:   "Test feed: " + title,
		FetchInterval: 3600,
		Enabled:       true,
	}

	err := repos.Feed.CreateFeed(context.Background(), feed)
	require.NoError(t, err)
	require.NotZero(t, feed.ID)

	return feed
}
