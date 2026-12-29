package repository

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/newscope/pkg/domain"
)

func createReadTestItem(t *testing.T, repos *Repositories, feedID int64, guid, title string, published time.Time, score float64, topics []string) *domain.Item {
	t.Helper()
	item := &domain.Item{
		FeedID:      feedID,
		GUID:        guid,
		Title:       title,
		Link:        "https://example.com/" + guid,
		Description: "description " + guid,
		Published:   published,
	}
	require.NoError(t, repos.Item.CreateItem(context.Background(), item))
	require.NoError(t, repos.Item.UpdateItemClassification(context.Background(), item.ID, &domain.Classification{
		GUID:        guid,
		Score:       score,
		Explanation: "explanation",
		Topics:      topics,
		Summary:     "summary " + guid,
	}))
	return item
}

func TestClassificationRepository_ReadState(t *testing.T) {
	repos, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()

	feed := createTestFeed(t, repos, "Read Feed")
	now := time.Now().UTC().Truncate(time.Second)
	item := createReadTestItem(t, repos, feed.ID, "read-1", "Readable", now, 8, []string{"tech"})

	// initial state is unread
	loaded, err := repos.Classification.GetClassifiedItem(ctx, item.ID)
	require.NoError(t, err)
	assert.False(t, loaded.IsRead())

	// mark read
	require.NoError(t, repos.Classification.MarkItemRead(ctx, item.ID, true))
	loaded, err = repos.Classification.GetClassifiedItem(ctx, item.ID)
	require.NoError(t, err)
	assert.True(t, loaded.IsRead())
	require.NotNil(t, loaded.ReadAt)

	// hide read filter excludes the item
	items, err := repos.Classification.GetClassifiedItems(ctx, &domain.ItemFilter{
		MinScore: 0, SortBy: "published", Limit: 10, HideRead: true,
	})
	require.NoError(t, err)
	assert.Empty(t, items)
	count, err := repos.Classification.GetClassifiedItemsCount(ctx, &domain.ItemFilter{MinScore: 0, HideRead: true})
	require.NoError(t, err)
	assert.Zero(t, count)

	// search is unaffected by HideRead
	searchItems, err := repos.Classification.SearchItems(ctx, "Readable", &domain.ItemFilter{MinScore: 0, Limit: 10, HideRead: true})
	require.NoError(t, err)
	assert.Len(t, searchItems, 1)

	// mark unread
	require.NoError(t, repos.Classification.MarkItemRead(ctx, item.ID, false))
	loaded, err = repos.Classification.GetClassifiedItem(ctx, item.ID)
	require.NoError(t, err)
	assert.False(t, loaded.IsRead())

	// missing item reports not found
	require.ErrorIs(t, repos.Classification.MarkItemRead(ctx, 99999, true), ErrItemNotFound)
}

func TestClassificationRepository_MarkAllReadFiltersAndRenderTime(t *testing.T) {
	repos, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()

	feedA := createTestFeed(t, repos, "Feed A")
	feedB := createTestFeed(t, repos, "Feed B")
	base := time.Now().UTC().Truncate(time.Second)
	itemEarly := createReadTestItem(t, repos, feedA.ID, "early", "Early", base.Add(-3*time.Hour), 8, []string{"tech"})
	itemMiddle := createReadTestItem(t, repos, feedA.ID, "middle", "Middle", base.Add(-2*time.Hour), 6, []string{"music"})
	itemLate := createReadTestItem(t, repos, feedB.ID, "late", "Late", base.Add(-time.Hour), 9, []string{"tech"})

	// set explicit classification timestamps: render time sits between middle and late
	_, err := repos.DB.ExecContext(ctx, `UPDATE items SET classified_at = '2024-01-01 10:00:00' WHERE id = ?`, itemEarly.ID)
	require.NoError(t, err)
	_, err = repos.DB.ExecContext(ctx, `UPDATE items SET classified_at = '2024-01-01 12:00:00' WHERE id = ?`, itemMiddle.ID)
	require.NoError(t, err)
	_, err = repos.DB.ExecContext(ctx, `UPDATE items SET classified_at = '2024-01-01 14:00:00' WHERE id = ?`, itemLate.ID)
	require.NoError(t, err)
	// middle is liked, late not
	require.NoError(t, repos.Classification.UpdateItemFeedback(ctx, itemMiddle.ID, &domain.Feedback{Type: domain.FeedbackLike}))

	renderTime, err := time.Parse(SQLiteDateFormat, "2024-01-01 13:00:00")
	require.NoError(t, err)

	t.Run("delay classification skipped", func(t *testing.T) {
		count, err := repos.Classification.MarkAllRead(ctx, &domain.ItemFilter{MinScore: 0, ClassifiedBefore: &renderTime})
		require.NoError(t, err)
		assert.Equal(t, int64(2), count)
		for _, id := range []int64{itemEarly.ID, itemMiddle.ID} {
			var readAt *time.Time
			require.NoError(t, repos.DB.GetContext(ctx, &readAt, "SELECT read_at FROM items WHERE id = ?", id))
			assert.NotNil(t, readAt)
		}
		var lateReadAt *time.Time
		require.NoError(t, repos.DB.GetContext(ctx, &lateReadAt, "SELECT read_at FROM items WHERE id = ?", itemLate.ID))
		assert.Nil(t, lateReadAt)
		// restore unread state
		for _, id := range []int64{itemEarly.ID, itemMiddle.ID} {
			require.NoError(t, repos.Classification.MarkItemRead(ctx, id, false))
		}
	})

	t.Run("filters are applied", func(t *testing.T) {
		count, err := repos.Classification.MarkAllRead(ctx, &domain.ItemFilter{
			MinScore: 7, Topic: "tech", ClassifiedBefore: &renderTime,
		})
		require.NoError(t, err)
		assert.Equal(t, int64(1), count) // only early matches score>=7, tech, <= render time
		var readAt *time.Time
		require.NoError(t, repos.DB.GetContext(ctx, &readAt, "SELECT read_at FROM items WHERE id = ?", itemEarly.ID))
		assert.NotNil(t, readAt)
	})

	t.Run("feed and liked filters", func(t *testing.T) {
		// unmark early first
		require.NoError(t, repos.Classification.MarkItemRead(ctx, itemEarly.ID, false))
		count, err := repos.Classification.MarkAllRead(ctx, &domain.ItemFilter{MinScore: 0, FeedName: "Feed A", ShowLikedOnly: true, ClassifiedBefore: &renderTime})
		require.NoError(t, err)
		assert.Equal(t, int64(1), count) // only middle (Feed A, liked)
		var earlyReadAt, middleReadAt *time.Time
		require.NoError(t, repos.DB.GetContext(ctx, &earlyReadAt, "SELECT read_at FROM items WHERE id = ?", itemEarly.ID))
		require.NoError(t, repos.DB.GetContext(ctx, &middleReadAt, "SELECT read_at FROM items WHERE id = ?", itemMiddle.ID))
		assert.Nil(t, earlyReadAt)
		assert.NotNil(t, middleReadAt)
	})
}

func TestClassificationRepository_CursorPagination(t *testing.T) {
	repos, cleanup := setupTestDB(t)
	defer cleanup()
	ctx := context.Background()

	feed := createTestFeed(t, repos, "Cursor Feed")
	base := time.Now().UTC().Truncate(time.Second)
	items := make([]*domain.Item, 0, 6)
	for i := 0; i < 6; i++ {
		items = append(items, createReadTestItem(t, repos, feed.ID, "cursor-"+string(rune('a'+i)), "Cursor "+string(rune('A'+i)), base.Add(-time.Duration(i)*time.Hour), 8-float64(i)*0.1, []string{"tech"}))
	}

	// page 1: items 0,1,2; read 0 and 1; next page from last shown item 2 must return 3,4,5
	require.NoError(t, repos.Classification.MarkItemRead(ctx, items[0].ID, true))
	require.NoError(t, repos.Classification.MarkItemRead(ctx, items[1].ID, true))
	page2, err := repos.Classification.GetClassifiedItems(ctx, &domain.ItemFilter{
		MinScore: 0, SortBy: "published", Limit: 3, HideRead: true, AfterID: items[2].ID,
	})
	require.NoError(t, err)
	require.Len(t, page2, 3)
	assert.Equal(t, items[3].ID, page2[0].ID)
	assert.Equal(t, items[4].ID, page2[1].ID)
	assert.Equal(t, items[5].ID, page2[2].ID)

	// backwards from item 3 gives the two items before it (0 and 1 are read and hidden, so 2 only)
	prev, err := repos.Classification.GetClassifiedItems(ctx, &domain.ItemFilter{
		MinScore: 0, SortBy: "published", Limit: 3, HideRead: true, BeforeID: items[3].ID,
	})
	require.NoError(t, err)
	require.Len(t, prev, 1)
	assert.Equal(t, items[2].ID, prev[0].ID)

	// cursor works for score sorting
	byScore, err := repos.Classification.GetClassifiedItems(ctx, &domain.ItemFilter{
		MinScore: 0, SortBy: "score", Limit: 2, HideRead: true, AfterID: items[2].ID,
	})
	require.NoError(t, err)
	require.Len(t, byScore, 2)
	assert.Equal(t, items[3].ID, byScore[0].ID)
	assert.Equal(t, items[4].ID, byScore[1].ID)
}

func TestInitSchema_MigratesReadAtColumn(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sqlx.Open("sqlite", dbPath)
	require.NoError(t, err)
	defer db.Close()

	schema, err := schemaFS.ReadFile("schema.sql")
	require.NoError(t, err)
	legacy := strings.ReplaceAll(string(schema), "    read_at DATETIME,\n", "")
	legacy = strings.ReplaceAll(legacy, "CREATE INDEX IF NOT EXISTS idx_items_read_at ON items(read_at);\n", "")
	_, err = db.ExecContext(context.Background(), legacy)
	require.NoError(t, err)

	require.NoError(t, initSchema(context.Background(), db))
	var count int
	require.NoError(t, db.GetContext(context.Background(), &count, "SELECT COUNT(*) FROM pragma_table_info('items') WHERE name = 'read_at'"))
	assert.Equal(t, 1, count)
	// rerun is idempotent
	require.NoError(t, initSchema(context.Background(), db))
}
