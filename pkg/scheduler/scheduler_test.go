package scheduler

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/umputun/newscope/pkg/content"
	"github.com/umputun/newscope/pkg/domain"
	"github.com/umputun/newscope/pkg/llm"
	"github.com/umputun/newscope/pkg/repository"
	"github.com/umputun/newscope/pkg/scheduler/mocks"
)

// setupBasicItemManagerMocks sets up common mock implementations for ItemManager
func setupBasicItemManagerMocks(itemManager *mocks.ItemManagerMock) {
	itemManager.UpdateItemProcessedFunc = func(ctx context.Context, itemID int64, extraction *domain.ExtractedContent, classification *domain.Classification) error {
		return nil
	}

	itemManager.UpdateItemExtractionFunc = func(ctx context.Context, itemID int64, extraction *domain.ExtractedContent) error {
		return nil
	}

	itemManager.GetUnclassifiedItemIDsFunc = func(ctx context.Context) ([]int64, error) {
		return nil, nil
	}

	itemManager.GetItemIDsNeedingExtractionFunc = func(ctx context.Context) ([]int64, error) {
		return nil, nil
	}

	itemManager.GetItemWithExtractedContentFunc = func(ctx context.Context, id int64) (*domain.Item, error) {
		// return a basic item with extracted content populated
		return &domain.Item{
			ID:      id,
			Content: "extracted content for classification",
			Title:   fmt.Sprintf("Item %d", id),
		}, nil
	}
}

func TestNewScheduler(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		UpdateInterval:        5 * time.Minute,
		MaxWorkers:            3,
	}
	scheduler := NewScheduler(params)

	assert.NotNil(t, scheduler)
	assert.Equal(t, 5*time.Minute, scheduler.updateInterval)
	assert.NotNil(t, scheduler.feedProcessor)
	assert.NotNil(t, scheduler.preferenceManager)
}

func TestNewScheduler_DefaultConfig(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		// config values should be set by config loader, not by scheduler
		UpdateInterval:             30 * time.Minute,
		MaxWorkers:                 5,
		PreferenceSummaryThreshold: 10,
		CleanupAge:                 168 * time.Hour,
		CleanupMinScore:            5.0,
		CleanupInterval:            24 * time.Hour,
		RetryAttempts:              5,
		RetryInitialDelay:          100 * time.Millisecond,
		RetryMaxDelay:              5 * time.Second,
		RetryJitter:                0.3,
	}
	scheduler := NewScheduler(params)

	assert.NotNil(t, scheduler)
	assert.Equal(t, 30*time.Minute, scheduler.updateInterval)
	assert.Equal(t, 168*time.Hour, scheduler.cleanupAge)
	assert.InEpsilon(t, 5.0, scheduler.cleanupMinScore, 0.001)
	assert.Equal(t, 24*time.Hour, scheduler.cleanupInterval)
	assert.NotNil(t, scheduler.feedProcessor)
	assert.NotNil(t, scheduler.preferenceManager)
}

func TestScheduler_UpdateFeedNow(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		UpdateInterval:        time.Hour, // long interval to prevent auto-updates
		MaxWorkers:            1,         // single worker for processing
	}
	scheduler := NewScheduler(params)

	testFeed := &domain.Feed{
		ID:            1,
		URL:           "https://example.com/feed.xml",
		Title:         "Test Feed",
		FetchInterval: 3600,
	}

	testParsedFeed := &domain.ParsedFeed{
		Title: "Test Feed",
		Items: []domain.ParsedItem{
			{
				GUID:        "item1",
				Title:       "Test Item",
				Link:        "https://example.com/item1",
				Description: "Test description",
				Published:   time.Now(),
			},
		},
	}

	// setup expectations using generated mocks
	feedManager.GetFeedFunc = func(ctx context.Context, id int64) (*domain.Feed, error) {
		assert.Equal(t, int64(1), id)
		return testFeed, nil
	}

	parser.ParseFunc = func(ctx context.Context, url string) (*domain.ParsedFeed, error) {
		assert.Equal(t, testFeed.URL, url)
		return testParsedFeed, nil
	}

	itemManager.ItemExistsFunc = func(ctx context.Context, feedID int64, guid string) (bool, error) {
		assert.Equal(t, testFeed.ID, feedID)
		assert.Equal(t, "item1", guid)
		return false, nil
	}

	itemManager.ItemExistsByTitleOrURLFunc = func(ctx context.Context, title, url string) (bool, error) {
		assert.Equal(t, "Test Item", title)
		assert.Equal(t, "https://example.com/item1", url)
		return false, nil
	}

	itemManager.CreateItemFunc = func(ctx context.Context, item *domain.Item) error {
		assert.Equal(t, testFeed.ID, item.FeedID)
		assert.Equal(t, "item1", item.GUID)
		assert.Equal(t, "Test Item", item.Title)
		item.ID = 123 // simulate database assigning ID
		return nil
	}

	feedManager.UpdateFeedFetchedFunc = func(ctx context.Context, feedID int64, nextFetch time.Time) error {
		assert.Equal(t, testFeed.ID, feedID)
		// nextFetch should be in the future, but allow some timing slack
		assert.True(t, nextFetch.After(time.Now().Add(-time.Second)))
		return nil
	}

	// setup mocks for background processing
	extractor.ExtractFunc = func(ctx context.Context, url string) (*content.ExtractResult, error) {
		return &content.ExtractResult{
			Content:     "extracted content",
			RichContent: "<p>rich content</p>",
		}, nil
	}

	classificationManager.GetRecentFeedbackFunc = func(ctx context.Context, feedbackType string, limit int) ([]domain.FeedbackExample, error) {
		return []domain.FeedbackExample{}, nil
	}

	classificationManager.GetTopicsFunc = func(ctx context.Context) ([]string, error) {
		return []string{"tech"}, nil
	}

	settingManager.GetSettingFunc = func(ctx context.Context, key string) (string, error) {
		return "", nil
	}

	classifier.ClassifyItemsFunc = func(ctx context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
		return []domain.Classification{{
			GUID:        req.Articles[0].GUID,
			Score:       7.5,
			Explanation: "test classification",
			Topics:      []string{"tech"},
			Summary:     "test summary",
		}}, nil
	}

	setupBasicItemManagerMocks(itemManager)

	// execute
	err := scheduler.UpdateFeedNow(context.Background(), 1)

	// wait for background processing to complete
	time.Sleep(100 * time.Millisecond)

	// verify
	require.NoError(t, err)
	assert.Len(t, feedManager.GetFeedCalls(), 1)
	assert.Len(t, parser.ParseCalls(), 1)
	assert.Len(t, itemManager.ItemExistsCalls(), 1)
	assert.Len(t, itemManager.ItemExistsByTitleOrURLCalls(), 1)
	assert.Len(t, itemManager.CreateItemCalls(), 1)
	assert.Len(t, feedManager.UpdateFeedFetchedCalls(), 1)
}

func TestScheduler_ExtractContentNow(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		RetryAttempts:         5,
		RetryInitialDelay:     10 * time.Millisecond,
		RetryMaxDelay:         100 * time.Millisecond,
		RetryJitter:           0.1,
	}
	scheduler := NewScheduler(params)

	testItem := &domain.Item{
		ID:    1,
		GUID:  "test-guid",
		Link:  "https://example.com/item1",
		Title: "Test Item",
	}

	extractResult := &content.ExtractResult{
		Content:     "Extracted content",
		RichContent: "<p>Rich content</p>",
	}

	classification := &domain.Classification{
		GUID:        testItem.GUID,
		Score:       8.5,
		Explanation: "Test classification",
		Topics:      []string{"tech"},
		Summary:     "Test summary",
	}

	// setup expectations
	itemManager.GetItemFunc = func(ctx context.Context, id int64) (*domain.Item, error) {
		assert.Equal(t, int64(1), id)
		return testItem, nil
	}

	extractor.ExtractFunc = func(ctx context.Context, url string) (*content.ExtractResult, error) {
		assert.Equal(t, testItem.Link, url)
		return extractResult, nil
	}

	classificationManager.GetRecentFeedbackFunc = func(ctx context.Context, feedbackType string, limit int) ([]domain.FeedbackExample, error) {
		assert.Empty(t, feedbackType)
		assert.Equal(t, 50, limit)
		return []domain.FeedbackExample{}, nil
	}

	classificationManager.GetTopicsFunc = func(ctx context.Context) ([]string, error) {
		return []string{"tech", "news"}, nil
	}

	settingManager.GetSettingFunc = func(ctx context.Context, key string) (string, error) {
		switch key {
		case "preference_summary":
			return "", nil
		case domain.SettingPreferredTopics:
			return "", nil
		case domain.SettingAvoidedTopics:
			return "", nil
		default:
			t.Fatalf("unexpected setting key: %s", key)
			return "", nil
		}
	}

	classifier.ClassifyItemsFunc = func(ctx context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
		assert.Len(t, req.Articles, 1)
		assert.Equal(t, extractResult.Content, req.Articles[0].Content) // content should be set
		assert.Empty(t, req.Feedbacks)
		assert.Equal(t, []string{"tech", "news"}, req.CanonicalTopics)
		assert.Empty(t, req.PreferenceSummary)
		return []domain.Classification{*classification}, nil
	}

	itemManager.UpdateItemExtractionFunc = func(ctx context.Context, itemID int64, extraction *domain.ExtractedContent) error {
		assert.Equal(t, testItem.ID, itemID)
		assert.Equal(t, extractResult.Content, extraction.PlainText)
		assert.Equal(t, extractResult.RichContent, extraction.RichHTML)
		assert.False(t, extraction.ExtractedAt.IsZero())
		return nil
	}

	itemManager.UpdateItemProcessedFunc = func(ctx context.Context, itemID int64, extraction *domain.ExtractedContent, class *domain.Classification) error {
		assert.Equal(t, testItem.ID, itemID)
		assert.Nil(t, extraction) // extraction is nil in batch processing since it's saved separately
		assert.Equal(t, classification.GUID, class.GUID)
		assert.InEpsilon(t, classification.Score, class.Score, 0.001)
		assert.Equal(t, classification.Explanation, class.Explanation)
		assert.Equal(t, classification.Topics, class.Topics)
		assert.Equal(t, classification.Summary, class.Summary)
		assert.False(t, class.ClassifiedAt.IsZero()) // ensure ClassifiedAt is set
		return nil
	}

	// execute
	err := scheduler.ExtractContentNow(context.Background(), 1)

	// verify
	require.NoError(t, err)
	assert.Len(t, itemManager.GetItemCalls(), 1)
	assert.Len(t, extractor.ExtractCalls(), 1)
	assert.Len(t, classificationManager.GetRecentFeedbackCalls(), 1)
	assert.Len(t, classificationManager.GetTopicsCalls(), 1)
	assert.Len(t, settingManager.GetSettingCalls(), 3) // preference_summary, preferred_topics, avoided_topics
	assert.Len(t, classifier.ClassifyItemsCalls(), 1)
	assert.Len(t, itemManager.UpdateItemProcessedCalls(), 1)
}

func TestScheduler_StartStop(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	// setup basic mocks to prevent panics
	setupBasicItemManagerMocks(itemManager)

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		UpdateInterval:        100 * time.Millisecond, // short interval for testing
		MaxWorkers:            1,
	}
	scheduler := NewScheduler(params)

	// setup minimal expectations for feed update
	feedManager.GetFeedsFunc = func(ctx context.Context, enabledOnly bool) ([]domain.Feed, error) {
		assert.True(t, enabledOnly)
		return []domain.Feed{}, nil
	}

	// setup cleanup mock to prevent panic
	itemManager.DeleteOldItemsFunc = func(ctx context.Context, age time.Duration, minScore float64) (int64, error) {
		return 0, nil
	}

	ctx, cancel := context.WithCancel(context.Background())

	// start scheduler
	scheduler.Start(ctx)

	// let it run briefly
	time.Sleep(150 * time.Millisecond)

	// stop scheduler
	cancel()
	scheduler.Stop()

	// verify at least one call was made
	assert.GreaterOrEqual(t, len(feedManager.GetFeedsCalls()), 1)
}

func TestScheduler_ProcessItem_ExtractionError(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		RetryAttempts:         5,
		RetryInitialDelay:     10 * time.Millisecond,
		RetryMaxDelay:         100 * time.Millisecond,
		RetryJitter:           0.1,
	}
	scheduler := NewScheduler(params)

	testItem := &domain.Item{
		ID:   1,
		GUID: "test-guid",
		Link: "https://example.com/item1",
	}

	// setup extraction to fail
	extractor.ExtractFunc = func(ctx context.Context, url string) (*content.ExtractResult, error) {
		return nil, assert.AnError
	}

	// setup item manager to expect extraction error update
	itemManager.UpdateItemExtractionFunc = func(ctx context.Context, itemID int64, extraction *domain.ExtractedContent) error {
		assert.Equal(t, testItem.ID, itemID)
		assert.NotEmpty(t, extraction.Error)
		assert.False(t, extraction.ExtractedAt.IsZero())
		return nil
	}

	// execute - processItem is private, so we use ExtractContentNow
	itemManager.GetItemFunc = func(ctx context.Context, id int64) (*domain.Item, error) {
		return testItem, nil
	}

	err := scheduler.ExtractContentNow(context.Background(), 1)

	// verify - should not return error but should call UpdateItemExtraction
	require.NoError(t, err)
	assert.Len(t, extractor.ExtractCalls(), 1)
	assert.Len(t, itemManager.UpdateItemExtractionCalls(), 1)
	// should not attempt classification after extraction error
	assert.Empty(t, classifier.ClassifyItemsCalls())
}

func TestScheduler_ProcessItem_ClassificationError(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		RetryAttempts:         5,
		RetryInitialDelay:     10 * time.Millisecond,
		RetryMaxDelay:         100 * time.Millisecond,
		RetryJitter:           0.1,
	}
	scheduler := NewScheduler(params)

	testItem := &domain.Item{
		ID:   1,
		GUID: "test-guid",
		Link: "https://example.com/item1",
	}

	// setup successful extraction
	extractor.ExtractFunc = func(ctx context.Context, url string) (*content.ExtractResult, error) {
		return &content.ExtractResult{
			Content:     "Extracted content",
			RichContent: "<p>Rich content</p>",
		}, nil
	}

	// setup classification dependencies
	classificationManager.GetRecentFeedbackFunc = func(ctx context.Context, feedbackType string, limit int) ([]domain.FeedbackExample, error) {
		return []domain.FeedbackExample{}, nil
	}

	classificationManager.GetTopicsFunc = func(ctx context.Context) ([]string, error) {
		return []string{"tech"}, nil
	}

	settingManager.GetSettingFunc = func(ctx context.Context, key string) (string, error) {
		return "", nil
	}

	// setup classification to fail
	classifier.ClassifyItemsFunc = func(ctx context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
		return nil, assert.AnError
	}

	// setup missing mock for extraction update
	itemManager.UpdateItemExtractionFunc = func(ctx context.Context, itemID int64, extraction *domain.ExtractedContent) error {
		return nil
	}

	// execute - processItem is private, so we use ExtractContentNow
	itemManager.GetItemFunc = func(ctx context.Context, id int64) (*domain.Item, error) {
		return testItem, nil
	}

	err := scheduler.ExtractContentNow(context.Background(), 1)

	// verify - should not return error but should not call UpdateItemProcessed
	require.NoError(t, err)
	assert.Len(t, extractor.ExtractCalls(), 1)
	assert.Len(t, classifier.ClassifyItemsCalls(), 1)
	assert.Empty(t, itemManager.UpdateItemProcessedCalls()) // should not be called after classification error
}

func TestScheduler_ProcessItem_NoClassificationResults(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		RetryAttempts:         5,
		RetryInitialDelay:     10 * time.Millisecond,
		RetryMaxDelay:         100 * time.Millisecond,
		RetryJitter:           0.1,
	}
	scheduler := NewScheduler(params)

	testItem := &domain.Item{
		ID:   1,
		GUID: "test-guid",
		Link: "https://example.com/item1",
	}

	// setup successful extraction
	extractor.ExtractFunc = func(ctx context.Context, url string) (*content.ExtractResult, error) {
		return &content.ExtractResult{
			Content:     "Extracted content",
			RichContent: "<p>Rich content</p>",
		}, nil
	}

	// setup classification dependencies
	classificationManager.GetRecentFeedbackFunc = func(ctx context.Context, feedbackType string, limit int) ([]domain.FeedbackExample, error) {
		return []domain.FeedbackExample{}, nil
	}

	classificationManager.GetTopicsFunc = func(ctx context.Context) ([]string, error) {
		return []string{"tech"}, nil
	}

	settingManager.GetSettingFunc = func(ctx context.Context, key string) (string, error) {
		return "", nil
	}

	// setup classification to return empty results
	classifier.ClassifyItemsFunc = func(ctx context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
		return []domain.Classification{}, nil // empty results
	}

	// setup missing mock for extraction update
	itemManager.UpdateItemExtractionFunc = func(ctx context.Context, itemID int64, extraction *domain.ExtractedContent) error {
		return nil
	}

	// execute - processItem is private, so we use ExtractContentNow
	itemManager.GetItemFunc = func(ctx context.Context, id int64) (*domain.Item, error) {
		return testItem, nil
	}

	err := scheduler.ExtractContentNow(context.Background(), 1)

	// verify - should not return error but should not call UpdateItemProcessed
	require.NoError(t, err)
	assert.Len(t, extractor.ExtractCalls(), 1)
	assert.Len(t, classifier.ClassifyItemsCalls(), 1)
	assert.Empty(t, itemManager.UpdateItemProcessedCalls()) // should not be called with empty results
}

func TestScheduler_UpdateFeed_ParseError(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		RetryAttempts:         5,
		RetryInitialDelay:     10 * time.Millisecond,
		RetryMaxDelay:         100 * time.Millisecond,
		RetryJitter:           0.1,
	}
	scheduler := NewScheduler(params)

	testFeed := &domain.Feed{
		ID:  1,
		URL: "https://example.com/feed.xml",
	}

	// setup feed manager
	feedManager.GetFeedFunc = func(ctx context.Context, id int64) (*domain.Feed, error) {
		return testFeed, nil
	}

	// setup parser to fail
	parser.ParseFunc = func(ctx context.Context, url string) (*domain.ParsedFeed, error) {
		return nil, assert.AnError
	}

	// setup feed manager to expect error update
	feedManager.UpdateFeedErrorFunc = func(ctx context.Context, feedID int64, errMsg string) error {
		assert.Equal(t, testFeed.ID, feedID)
		assert.NotEmpty(t, errMsg)
		return nil
	}

	// execute
	err := scheduler.UpdateFeedNow(context.Background(), 1)

	// verify - should not return error but should call UpdateFeedError
	require.NoError(t, err)
	assert.Len(t, parser.ParseCalls(), 1)
	assert.Len(t, feedManager.UpdateFeedErrorCalls(), 1)
	assert.Empty(t, itemManager.CreateItemCalls()) // should not create items after parse error
}

func TestScheduler_UpdateFeed_DuplicateItems(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		RetryAttempts:         5,
		RetryInitialDelay:     10 * time.Millisecond,
		RetryMaxDelay:         100 * time.Millisecond,
		RetryJitter:           0.1,
	}
	scheduler := NewScheduler(params)

	testFeed := &domain.Feed{
		ID:            1,
		URL:           "https://example.com/feed.xml",
		FetchInterval: 3600,
	}

	testParsedFeed := &domain.ParsedFeed{
		Items: []domain.ParsedItem{
			{
				GUID:  "existing-item",
				Title: "Existing Item",
				Link:  "https://example.com/existing",
			},
			{
				GUID:  "new-item",
				Title: "New Item",
				Link:  "https://example.com/new",
			},
		},
	}

	// setup feed and parser
	feedManager.GetFeedFunc = func(ctx context.Context, id int64) (*domain.Feed, error) {
		return testFeed, nil
	}

	parser.ParseFunc = func(ctx context.Context, url string) (*domain.ParsedFeed, error) {
		return testParsedFeed, nil
	}

	// setup item existence checks
	itemManager.ItemExistsFunc = func(ctx context.Context, feedID int64, guid string) (bool, error) {
		if guid == "existing-item" {
			return true, nil // already exists
		}
		return false, nil // new item
	}

	itemManager.ItemExistsByTitleOrURLFunc = func(ctx context.Context, title, url string) (bool, error) {
		return false, nil // no duplicates by title/url
	}

	// setup item creation
	itemManager.CreateItemFunc = func(ctx context.Context, item *domain.Item) error {
		assert.Equal(t, "new-item", item.GUID) // should only create new item
		return nil
	}

	// setup feed update
	feedManager.UpdateFeedFetchedFunc = func(ctx context.Context, feedID int64, nextFetch time.Time) error {
		return nil
	}

	// setup mocks for background processing
	extractor.ExtractFunc = func(ctx context.Context, url string) (*content.ExtractResult, error) {
		return &content.ExtractResult{
			Content:     "extracted content",
			RichContent: "<p>rich content</p>",
		}, nil
	}

	classificationManager.GetRecentFeedbackFunc = func(ctx context.Context, feedbackType string, limit int) ([]domain.FeedbackExample, error) {
		return []domain.FeedbackExample{}, nil
	}

	classificationManager.GetTopicsFunc = func(ctx context.Context) ([]string, error) {
		return []string{"tech"}, nil
	}

	settingManager.GetSettingFunc = func(ctx context.Context, key string) (string, error) {
		return "", nil
	}

	classifier.ClassifyItemsFunc = func(ctx context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
		return []domain.Classification{{
			GUID:        req.Articles[0].GUID,
			Score:       7.5,
			Explanation: "test classification",
			Topics:      []string{"tech"},
			Summary:     "test summary",
		}}, nil
	}

	setupBasicItemManagerMocks(itemManager)

	// execute
	err := scheduler.UpdateFeedNow(context.Background(), 1)

	// verify
	require.NoError(t, err)
	assert.Len(t, itemManager.ItemExistsCalls(), 2)             // checked both items
	assert.Len(t, itemManager.ItemExistsByTitleOrURLCalls(), 1) // only for new item
	assert.Len(t, itemManager.CreateItemCalls(), 1)             // only created new item
	assert.Len(t, feedManager.UpdateFeedFetchedCalls(), 1)      // updated feed timestamp
}

func TestScheduler_UpdateAllFeeds_GetFeedsError(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		UpdateInterval:        100 * time.Millisecond,
		MaxWorkers:            1,
	}
	scheduler := NewScheduler(params)

	// setup GetFeeds to fail
	feedManager.GetFeedsFunc = func(ctx context.Context, enabledOnly bool) ([]domain.Feed, error) {
		return nil, assert.AnError
	}

	// setup mocks for background processing (in case there are residual items from other tests)
	extractor.ExtractFunc = func(ctx context.Context, url string) (*content.ExtractResult, error) {
		return &content.ExtractResult{
			Content:     "extracted content",
			RichContent: "<p>rich content</p>",
		}, nil
	}

	classificationManager.GetRecentFeedbackFunc = func(ctx context.Context, feedbackType string, limit int) ([]domain.FeedbackExample, error) {
		return []domain.FeedbackExample{}, nil
	}

	classificationManager.GetTopicsFunc = func(ctx context.Context) ([]string, error) {
		return []string{"tech"}, nil
	}

	settingManager.GetSettingFunc = func(ctx context.Context, key string) (string, error) {
		return "", nil
	}

	classifier.ClassifyItemsFunc = func(ctx context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
		return []domain.Classification{}, nil
	}

	setupBasicItemManagerMocks(itemManager)

	// setup cleanup mock to prevent panic
	itemManager.DeleteOldItemsFunc = func(ctx context.Context, age time.Duration, minScore float64) (int64, error) {
		return 0, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// start scheduler and let it run briefly
	scheduler.Start(ctx)
	time.Sleep(150 * time.Millisecond)
	cancel()
	scheduler.Stop()

	// verify - should call GetFeeds but not attempt to process any feeds
	assert.GreaterOrEqual(t, len(feedManager.GetFeedsCalls()), 1)
	assert.Empty(t, parser.ParseCalls()) // should not parse if GetFeeds fails
}

func TestScheduler_UpdateAllFeeds_MultipleFeeds(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		UpdateInterval:        100 * time.Millisecond,
		MaxWorkers:            2, // multiple workers
	}
	scheduler := NewScheduler(params)

	testFeeds := []domain.Feed{
		{ID: 1, URL: "https://example.com/feed1.xml", FetchInterval: 3600},
		{ID: 2, URL: "https://example.com/feed2.xml", FetchInterval: 3600},
	}

	// setup GetFeeds to return multiple feeds
	feedManager.GetFeedsFunc = func(ctx context.Context, enabledOnly bool) ([]domain.Feed, error) {
		assert.True(t, enabledOnly)
		return testFeeds, nil
	}

	// setup parser to return empty feeds (no items)
	parser.ParseFunc = func(ctx context.Context, url string) (*domain.ParsedFeed, error) {
		return &domain.ParsedFeed{Items: []domain.ParsedItem{}}, nil
	}

	// setup feed updates
	feedManager.UpdateFeedFetchedFunc = func(ctx context.Context, feedID int64, nextFetch time.Time) error {
		assert.Contains(t, []int64{1, 2}, feedID)
		return nil
	}

	// setup mocks for background processing
	extractor.ExtractFunc = func(ctx context.Context, url string) (*content.ExtractResult, error) {
		return &content.ExtractResult{
			Content:     "extracted content",
			RichContent: "<p>rich content</p>",
		}, nil
	}

	classificationManager.GetRecentFeedbackFunc = func(ctx context.Context, feedbackType string, limit int) ([]domain.FeedbackExample, error) {
		return []domain.FeedbackExample{}, nil
	}

	classificationManager.GetTopicsFunc = func(ctx context.Context) ([]string, error) {
		return []string{"tech"}, nil
	}

	settingManager.GetSettingFunc = func(ctx context.Context, key string) (string, error) {
		return "", nil
	}

	classifier.ClassifyItemsFunc = func(ctx context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
		return []domain.Classification{}, nil // empty results for quick test
	}

	setupBasicItemManagerMocks(itemManager)

	// setup cleanup mock to prevent panic
	itemManager.DeleteOldItemsFunc = func(ctx context.Context, age time.Duration, minScore float64) (int64, error) {
		return 0, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// start scheduler and let it run briefly
	scheduler.Start(ctx)
	time.Sleep(200 * time.Millisecond) // longer time for multiple feeds
	cancel()
	scheduler.Stop()

	// verify - should process both feeds
	assert.GreaterOrEqual(t, len(feedManager.GetFeedsCalls()), 1)
	assert.GreaterOrEqual(t, len(parser.ParseCalls()), 2)                  // should parse both feeds
	assert.GreaterOrEqual(t, len(feedManager.UpdateFeedFetchedCalls()), 2) // should update both feeds
}

func TestScheduler_UpdateFeed_ItemCreationError(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		RetryAttempts:         5,
		RetryInitialDelay:     10 * time.Millisecond,
		RetryMaxDelay:         100 * time.Millisecond,
		RetryJitter:           0.1,
	}
	scheduler := NewScheduler(params)

	testFeed := &domain.Feed{
		ID:            1,
		URL:           "https://example.com/feed.xml",
		FetchInterval: 3600,
	}

	testParsedFeed := &domain.ParsedFeed{
		Items: []domain.ParsedItem{
			{GUID: "item1", Title: "Item 1", Link: "https://example.com/item1"},
		},
	}

	// setup feed and parser
	feedManager.GetFeedFunc = func(ctx context.Context, id int64) (*domain.Feed, error) {
		return testFeed, nil
	}

	parser.ParseFunc = func(ctx context.Context, url string) (*domain.ParsedFeed, error) {
		return testParsedFeed, nil
	}

	// setup item checks to pass
	itemManager.ItemExistsFunc = func(ctx context.Context, feedID int64, guid string) (bool, error) {
		return false, nil
	}

	itemManager.ItemExistsByTitleOrURLFunc = func(ctx context.Context, title, url string) (bool, error) {
		return false, nil
	}

	// setup item creation to fail with a lock error to trigger retries
	itemManager.CreateItemFunc = func(ctx context.Context, item *domain.Item) error {
		return fmt.Errorf("database is locked")
	}

	// setup feed update to still succeed
	feedManager.UpdateFeedFetchedFunc = func(ctx context.Context, feedID int64, nextFetch time.Time) error {
		return nil
	}

	// setup mocks for background processing
	extractor.ExtractFunc = func(ctx context.Context, url string) (*content.ExtractResult, error) {
		return &content.ExtractResult{
			Content:     "extracted content",
			RichContent: "<p>rich content</p>",
		}, nil
	}

	classificationManager.GetRecentFeedbackFunc = func(ctx context.Context, feedbackType string, limit int) ([]domain.FeedbackExample, error) {
		return []domain.FeedbackExample{}, nil
	}

	classificationManager.GetTopicsFunc = func(ctx context.Context) ([]string, error) {
		return []string{"tech"}, nil
	}

	settingManager.GetSettingFunc = func(ctx context.Context, key string) (string, error) {
		return "", nil
	}

	classifier.ClassifyItemsFunc = func(ctx context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
		return []domain.Classification{}, nil // empty results for quick test
	}

	setupBasicItemManagerMocks(itemManager)

	// execute
	err := scheduler.UpdateFeedNow(context.Background(), 1)

	// verify - should not return error but should still update feed
	require.NoError(t, err)
	assert.Len(t, itemManager.CreateItemCalls(), 5)        // 5 attempts due to retry logic (default)
	assert.Len(t, feedManager.UpdateFeedFetchedCalls(), 1) // should still update feed timestamp
}

func TestScheduler_UpdateFeed_EmptyTitle(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                parser,
		Extractor:             extractor,
		Classifier:            classifier,
		RetryAttempts:         5,
		RetryInitialDelay:     10 * time.Millisecond,
		RetryMaxDelay:         100 * time.Millisecond,
		RetryJitter:           0.1,
	}
	scheduler := NewScheduler(params)

	testFeed := &domain.Feed{
		ID:            1,
		URL:           "https://example.com/feed.xml",
		Title:         "", // empty title - should use URL in logs
		FetchInterval: 3600,
	}

	testParsedFeed := &domain.ParsedFeed{
		Items: []domain.ParsedItem{},
	}

	// setup feed and parser
	feedManager.GetFeedFunc = func(ctx context.Context, id int64) (*domain.Feed, error) {
		return testFeed, nil
	}

	parser.ParseFunc = func(ctx context.Context, url string) (*domain.ParsedFeed, error) {
		return testParsedFeed, nil
	}

	// setup feed update
	feedManager.UpdateFeedFetchedFunc = func(ctx context.Context, feedID int64, nextFetch time.Time) error {
		return nil
	}

	// execute
	err := scheduler.UpdateFeedNow(context.Background(), 1)

	// verify - should handle empty title gracefully
	require.NoError(t, err)
	assert.Len(t, parser.ParseCalls(), 1)
	assert.Len(t, feedManager.UpdateFeedFetchedCalls(), 1)
}

func TestScheduler_PerformCleanup(t *testing.T) {
	t.Run("successful cleanup", func(t *testing.T) {
		itemManager := &mocks.ItemManagerMock{
			DeleteOldItemsFunc: func(ctx context.Context, age time.Duration, minScore float64) (int64, error) {
				assert.Equal(t, 168*time.Hour, age)       // 1 week
				assert.InEpsilon(t, 5.0, minScore, 0.001) // default min score
				return 10, nil                            // deleted 10 items
			},
		}

		scheduler := &Scheduler{
			itemManager:     itemManager,
			cleanupAge:      168 * time.Hour,
			cleanupMinScore: 5.0,
		}

		// execute
		scheduler.performCleanup(context.Background())

		// verify
		assert.Len(t, itemManager.DeleteOldItemsCalls(), 1)
	})

	t.Run("cleanup error", func(t *testing.T) {
		itemManager := &mocks.ItemManagerMock{
			DeleteOldItemsFunc: func(ctx context.Context, age time.Duration, minScore float64) (int64, error) {
				return 0, assert.AnError
			},
		}

		scheduler := &Scheduler{
			itemManager:     itemManager,
			cleanupAge:      168 * time.Hour,
			cleanupMinScore: 5.0,
		}

		// execute - should not panic on error
		scheduler.performCleanup(context.Background())

		// verify
		assert.Len(t, itemManager.DeleteOldItemsCalls(), 1)
	})

	t.Run("no items to cleanup", func(t *testing.T) {
		itemManager := &mocks.ItemManagerMock{
			DeleteOldItemsFunc: func(ctx context.Context, age time.Duration, minScore float64) (int64, error) {
				return 0, nil // no items deleted
			},
		}

		scheduler := &Scheduler{
			itemManager:     itemManager,
			cleanupAge:      24 * time.Hour,
			cleanupMinScore: 8.0,
		}

		// execute
		scheduler.performCleanup(context.Background())

		// verify
		assert.Len(t, itemManager.DeleteOldItemsCalls(), 1)
	})
}

func TestScheduler_CleanupWorker(t *testing.T) {
	itemManager := &mocks.ItemManagerMock{
		DeleteOldItemsFunc: func(ctx context.Context, age time.Duration, minScore float64) (int64, error) {
			return 5, nil
		},
	}
	setupBasicItemManagerMocks(itemManager)

	feedManager := &mocks.FeedManagerMock{
		GetFeedsFunc: func(ctx context.Context, enabledOnly bool) ([]domain.Feed, error) {
			return []domain.Feed{}, nil
		},
	}

	extractor := &mocks.ExtractorMock{
		ExtractFunc: func(ctx context.Context, url string) (*content.ExtractResult, error) {
			return &content.ExtractResult{}, nil
		},
	}

	classificationManager := &mocks.ClassificationManagerMock{
		GetRecentFeedbackFunc: func(ctx context.Context, feedbackType string, limit int) ([]domain.FeedbackExample, error) {
			return []domain.FeedbackExample{}, nil
		},
		GetTopicsFunc: func(ctx context.Context) ([]string, error) {
			return []string{}, nil
		},
	}

	settingManager := &mocks.SettingManagerMock{
		GetSettingFunc: func(ctx context.Context, key string) (string, error) {
			return "", nil
		},
	}

	classifier := &mocks.ClassifierMock{
		ClassifyItemsFunc: func(ctx context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
			return []domain.Classification{}, nil
		},
	}

	params := Params{
		FeedManager:           feedManager,
		ItemManager:           itemManager,
		ClassificationManager: classificationManager,
		SettingManager:        settingManager,
		Parser:                &mocks.ParserMock{},
		Extractor:             extractor,
		Classifier:            classifier,
		UpdateInterval:        time.Hour,              // long interval to avoid feed updates
		CleanupInterval:       100 * time.Millisecond, // short interval for testing
		CleanupAge:            168 * time.Hour,
		CleanupMinScore:       5.0,
	}

	scheduler := NewScheduler(params)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// start scheduler
	scheduler.Start(ctx)

	// wait for cleanup to run at least twice
	time.Sleep(250 * time.Millisecond)

	// stop scheduler
	cancel()
	scheduler.Stop()

	// verify cleanup was called multiple times
	require.GreaterOrEqual(t, len(itemManager.DeleteOldItemsCalls()), 2)
}

func TestScheduler_CleanupConfig(t *testing.T) {
	t.Run("custom config values", func(t *testing.T) {
		params := Params{
			FeedManager:           &mocks.FeedManagerMock{},
			ItemManager:           &mocks.ItemManagerMock{},
			ClassificationManager: &mocks.ClassificationManagerMock{},
			SettingManager:        &mocks.SettingManagerMock{},
			Parser:                &mocks.ParserMock{},
			Extractor:             &mocks.ExtractorMock{},
			Classifier:            &mocks.ClassifierMock{},
			CleanupAge:            72 * time.Hour, // 3 days
			CleanupMinScore:       7.5,
			CleanupInterval:       12 * time.Hour,
		}

		scheduler := NewScheduler(params)

		assert.Equal(t, 72*time.Hour, scheduler.cleanupAge)
		assert.InEpsilon(t, 7.5, scheduler.cleanupMinScore, 0.001)
		assert.Equal(t, 12*time.Hour, scheduler.cleanupInterval)
	})
}

func TestScheduler_UpdateFeed_ItemCreationWithLockError(t *testing.T) {
	// setup dependencies
	feedManager := &mocks.FeedManagerMock{}
	itemManager := &mocks.ItemManagerMock{}
	classificationManager := &mocks.ClassificationManagerMock{}
	settingManager := &mocks.SettingManagerMock{}
	parser := &mocks.ParserMock{}
	extractor := &mocks.ExtractorMock{}
	classifier := &mocks.ClassifierMock{}

	params := Params{
		FeedManager:                feedManager,
		ItemManager:                itemManager,
		ClassificationManager:      classificationManager,
		SettingManager:             settingManager,
		Parser:                     parser,
		Extractor:                  extractor,
		Classifier:                 classifier,
		UpdateInterval:             100 * time.Millisecond,
		MaxWorkers:                 1,
		CleanupInterval:            24 * time.Hour,
		CleanupAge:                 7 * 24 * time.Hour,
		CleanupMinScore:            5.0,
		PreferenceSummaryThreshold: 25,
		RetryAttempts:              5,
		RetryInitialDelay:          10 * time.Millisecond,
		RetryMaxDelay:              100 * time.Millisecond,
		RetryJitter:                0.1,
	}

	scheduler := NewScheduler(params)

	// setup test data
	testFeed := &domain.Feed{
		ID:            1,
		URL:           "https://example.com/feed.xml",
		FetchInterval: 3600,
	}

	testParsedFeed := &domain.ParsedFeed{
		Items: []domain.ParsedItem{
			{GUID: "item1", Title: "Item 1", Link: "https://example.com/item1"},
		},
	}

	// setup feed and parser
	feedManager.GetFeedFunc = func(ctx context.Context, id int64) (*domain.Feed, error) {
		return testFeed, nil
	}

	parser.ParseFunc = func(ctx context.Context, url string) (*domain.ParsedFeed, error) {
		return testParsedFeed, nil
	}

	// setup item checks to pass
	itemManager.ItemExistsFunc = func(ctx context.Context, feedID int64, guid string) (bool, error) {
		return false, nil
	}

	itemManager.ItemExistsByTitleOrURLFunc = func(ctx context.Context, title, url string) (bool, error) {
		return false, nil
	}

	// setup item creation to fail with lock error initially, then succeed
	callCount := 0
	itemManager.CreateItemFunc = func(ctx context.Context, item *domain.Item) error {
		callCount++
		if callCount < 5 { // fail first 4 attempts
			return fmt.Errorf("SQLITE_BUSY: database is locked")
		}
		return nil
	}

	// setup feed update to succeed
	feedManager.UpdateFeedFetchedFunc = func(ctx context.Context, feedID int64, nextFetch time.Time) error {
		return nil
	}

	// setup mocks for background processing
	extractor.ExtractFunc = func(ctx context.Context, url string) (*content.ExtractResult, error) {
		return &content.ExtractResult{
			Content:     "extracted content",
			RichContent: "<p>rich content</p>",
		}, nil
	}

	classificationManager.GetRecentFeedbackFunc = func(ctx context.Context, feedbackType string, limit int) ([]domain.FeedbackExample, error) {
		return []domain.FeedbackExample{}, nil
	}

	classificationManager.GetTopicsFunc = func(ctx context.Context) ([]string, error) {
		return []string{"tech"}, nil
	}

	settingManager.GetSettingFunc = func(ctx context.Context, key string) (string, error) {
		return "", nil
	}

	classifier.ClassifyItemsFunc = func(ctx context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
		return []domain.Classification{
			{GUID: "item1", Score: 8, Explanation: "Good", Topics: []string{"tech"}},
		}, nil
	}

	setupBasicItemManagerMocks(itemManager)

	// execute
	err := scheduler.UpdateFeedNow(context.Background(), 1)

	// verify - should succeed after retries
	require.NoError(t, err)
	assert.Equal(t, 5, callCount) // should be called 5 times (initial + 4 retries)
	assert.Len(t, feedManager.UpdateFeedFetchedCalls(), 1)
}

func TestIsLockError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
		{
			name: "SQLITE_BUSY error",
			err:  fmt.Errorf("SQLITE_BUSY: database is busy"),
			want: true,
		},
		{
			name: "database is locked error",
			err:  fmt.Errorf("database is locked"),
			want: true,
		},
		{
			name: "database table is locked error",
			err:  fmt.Errorf("database table is locked"),
			want: true,
		},
		{
			name: "regular error",
			err:  fmt.Errorf("some other error"),
			want: false,
		},
		{
			name: "wrapped SQLITE_BUSY error",
			err:  fmt.Errorf("failed to update: %w", fmt.Errorf("SQLITE_BUSY")),
			want: true,
		},
		{
			name: "generic locked error",
			err:  fmt.Errorf("database operation failed: locked"),
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isLockError(tt.err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestScheduler_ProcessExistingItems(t *testing.T) {
	t.Run("processes unclassified items on startup", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		itemManager := &mocks.ItemManagerMock{}

		// items needing extraction
		itemsNeedingExtraction := []domain.Item{
			{ID: 1, Title: "Item 1", Link: "http://example.com/1"},
			{ID: 2, Title: "Item 2", Link: "http://example.com/2"},
		}

		// unclassified items with extracted content
		unclassifiedItems := []domain.Item{
			{ID: 3, Title: "Item 3", Link: "http://example.com/3", Content: "Extracted content 3"},
			{ID: 4, Title: "Item 4", Link: "http://example.com/4", Content: "Extracted content 4"},
			{ID: 5, Title: "Item 5", Link: "http://example.com/5", Content: "Extracted content 5"},
		}

		itemManager.GetItemIDsNeedingExtractionFunc = func(ctx context.Context) ([]int64, error) {
			return []int64{1, 2}, nil
		}

		itemManager.GetUnclassifiedItemIDsFunc = func(ctx context.Context) ([]int64, error) {
			return []int64{3, 4, 5}, nil
		}

		itemManager.GetItemWithExtractedContentFunc = func(ctx context.Context, id int64) (*domain.Item, error) {
			// return the item with its extracted content
			for _, item := range slices.Concat(itemsNeedingExtraction, unclassifiedItems) {
				if item.ID == id {
					return &item, nil
				}
			}
			return nil, fmt.Errorf("item not found")
		}

		scheduler := &Scheduler{
			itemManager:       itemManager,
			extractionEnabled: true,
		}

		processCh := make(chan domain.Item, 10)
		scheduler.wg.Add(1)

		go scheduler.processExistingItems(ctx, processCh, scheduler.findPendingItems(ctx))

		// collect all items sent to processing channel
		var processedItems []domain.Item
		done := make(chan struct{})
		go func() {
			for {
				select {
				case item := <-processCh:
					processedItems = append(processedItems, item)
					if len(processedItems) == 5 { // expecting 5 items total
						close(done)
						return
					}
				case <-time.After(100 * time.Millisecond):
					close(done)
					return
				}
			}
		}()

		<-done
		cancel()
		scheduler.wg.Wait()

		// verify all items were sent for processing
		assert.Len(t, processedItems, 5)

		// verify items needing extraction were sent first
		assert.Equal(t, int64(1), processedItems[0].ID)
		assert.Equal(t, int64(2), processedItems[1].ID)

		// verify unclassified items were sent after
		assert.Equal(t, int64(3), processedItems[2].ID)
		assert.Equal(t, int64(4), processedItems[3].ID)
		assert.Equal(t, int64(5), processedItems[4].ID)

		// verify content is preserved for unclassified items
		assert.Equal(t, "Extracted content 3", processedItems[2].Content)
	})

	t.Run("handles errors when getting items", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		itemManager := &mocks.ItemManagerMock{}

		itemManager.GetItemIDsNeedingExtractionFunc = func(ctx context.Context) ([]int64, error) {
			return nil, fmt.Errorf("database error")
		}

		itemManager.GetUnclassifiedItemIDsFunc = func(ctx context.Context) ([]int64, error) {
			return nil, fmt.Errorf("database error")
		}

		scheduler := &Scheduler{
			itemManager:       itemManager,
			extractionEnabled: true,
		}

		processCh := make(chan domain.Item, 10)
		scheduler.wg.Add(1)

		go scheduler.processExistingItems(ctx, processCh, scheduler.findPendingItems(ctx))

		// wait briefly for function to complete
		time.Sleep(50 * time.Millisecond)
		cancel()
		scheduler.wg.Wait()

		// verify no items were sent for processing
		select {
		case <-processCh:
			t.Fatal("no items should have been sent for processing")
		default:
			// expected - no items sent
		}
	})

	t.Run("skips extraction backlog with extraction disabled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		itemManager := &mocks.ItemManagerMock{}
		itemManager.GetItemIDsNeedingExtractionFunc = func(ctx context.Context) ([]int64, error) {
			return []int64{1}, nil
		}
		itemManager.GetUnclassifiedItemIDsFunc = func(ctx context.Context) ([]int64, error) {
			return nil, nil
		}

		scheduler := &Scheduler{itemManager: itemManager, extractionEnabled: false}

		processCh := make(chan domain.Item, 10)
		scheduler.wg.Add(1)

		go scheduler.processExistingItems(ctx, processCh, scheduler.findPendingItems(ctx))

		time.Sleep(50 * time.Millisecond)
		cancel()
		scheduler.wg.Wait()

		assert.Empty(t, itemManager.GetItemIDsNeedingExtractionCalls())
		select {
		case <-processCh:
			t.Fatal("no items should have been sent for processing")
		default:
		}
	})

	t.Run("handles empty result sets", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		itemManager := &mocks.ItemManagerMock{}

		itemManager.GetItemIDsNeedingExtractionFunc = func(ctx context.Context) ([]int64, error) {
			return nil, nil
		}

		itemManager.GetUnclassifiedItemIDsFunc = func(ctx context.Context) ([]int64, error) {
			return nil, nil
		}

		scheduler := &Scheduler{
			itemManager:       itemManager,
			extractionEnabled: true,
		}

		processCh := make(chan domain.Item, 10)
		scheduler.wg.Add(1)

		go scheduler.processExistingItems(ctx, processCh, scheduler.findPendingItems(ctx))

		// wait briefly for function to complete
		time.Sleep(50 * time.Millisecond)
		cancel()
		scheduler.wg.Wait()

		// verify no items were sent for processing
		select {
		case <-processCh:
			t.Fatal("no items should have been sent for processing")
		default:
			// expected - no items sent
		}
	})
}

func TestNewScheduler_ExtractionDisabled(t *testing.T) {
	s := NewScheduler(Params{
		FeedManager:           &mocks.FeedManagerMock{},
		ItemManager:           &mocks.ItemManagerMock{},
		ClassificationManager: &mocks.ClassificationManagerMock{},
		SettingManager:        &mocks.SettingManagerMock{},
		Parser:                &mocks.ParserMock{},
		Extractor:             nil,
		Classifier:            &mocks.ClassifierMock{},
		MaxWorkers:            1,
	})

	assert.False(t, s.extractionEnabled)
	assert.False(t, s.feedProcessor.extractionEnabled())

	err := s.ExtractContentNow(context.Background(), 1)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "disabled")
}

// a failing llm must not make startup queue the same items again.
func TestScheduler_StartupQueuesEachItemOnce(t *testing.T) {
	const total = 150
	repos := setupTestRepos(t)
	for i := range total {
		createPendingItem(t, repos, i, "saved text")
	}
	extractor, classifier := newTextExtractor("new text"), newFailingClassifier()
	s := newRepoScheduler(repos, extractor, classifier)

	processPending(t, s, s.findPendingItems(t.Context()))

	assert.Len(t, classifier.ClassifyItemsCalls(), total/10)
	contents := classifiedContents(classifier)
	assert.Len(t, contents, total)
	for guid, c := range contents {
		require.Equal(t, []string{"saved text"}, c, "item %s", guid)
	}
	assert.Empty(t, extractor.ExtractCalls())
}

func TestScheduler_StartupExtractsOnlyItemsWithoutSavedText(t *testing.T) {
	repos := setupTestRepos(t)
	saved := createPendingItem(t, repos, 1, "saved text")
	pending := createPendingItem(t, repos, 2, "")
	extractor, classifier := newTextExtractor("new text"), newFailingClassifier()
	s := newRepoScheduler(repos, extractor, classifier)

	processPending(t, s, s.findPendingItems(t.Context()))

	require.Len(t, extractor.ExtractCalls(), 1)
	assert.Equal(t, pending.Link, extractor.ExtractCalls()[0].URL)
	assert.Equal(t, map[string][]string{saved.GUID: {"saved text"}, pending.GUID: {"new text"}},
		classifiedContents(classifier))

	require.NoError(t, s.ExtractContentNow(t.Context(), saved.ID))
	require.Len(t, extractor.ExtractCalls(), 2)
	assert.Equal(t, saved.Link, extractor.ExtractCalls()[1].URL)
}

// an llm failure must not hide items that have no saved article text for good.
func TestScheduler_StartupScoresItemsWithFailedExtraction(t *testing.T) {
	repos := setupTestRepos(t)
	noText := createPendingItem(t, repos, 1, "")
	oldText := createPendingItem(t, repos, 2, "saved text")
	for _, id := range []int64{noText.ID, oldText.ID} {
		require.NoError(t, repos.Item.UpdateItemExtraction(t.Context(), id, &domain.ExtractedContent{Error: "status 403"}))
	}
	fresh := createPendingItem(t, repos, 3, "")
	extractor, classifier := newTextExtractor("new text"), newFailingClassifier()
	s := newRepoScheduler(repos, extractor, classifier)

	processPending(t, s, s.findPendingItems(t.Context()))

	assert.Equal(t, map[string][]string{noText.GUID: {"feed content"}, oldText.GUID: {"saved text"}, fresh.GUID: {"new text"}},
		classifiedContents(classifier))
	require.Len(t, extractor.ExtractCalls(), 1)
	assert.Equal(t, fresh.Link, extractor.ExtractCalls()[0].URL)

	require.NoError(t, s.ExtractContentNow(t.Context(), noText.ID))
	require.Len(t, extractor.ExtractCalls(), 2)
	assert.Equal(t, noText.Link, extractor.ExtractCalls()[1].URL)
}

func TestScheduler_StartupSkipsScoredItemsWithFailedExtraction(t *testing.T) {
	repos := setupTestRepos(t)
	item := createPendingItem(t, repos, 1, "")
	require.NoError(t, repos.Item.UpdateItemExtraction(t.Context(), item.ID, &domain.ExtractedContent{Error: "status 403"}))
	classifier := &mocks.ClassifierMock{
		ClassifyItemsFunc: func(_ context.Context, req llm.ClassifyRequest) ([]domain.Classification, error) {
			return []domain.Classification{{GUID: req.Articles[0].GUID, Score: 0}}, nil
		},
	}
	extractor := newTextExtractor("new text")
	s := newRepoScheduler(repos, extractor, classifier)

	processPending(t, s, s.findPendingItems(t.Context()))
	require.Len(t, classifier.ClassifyItemsCalls(), 1)

	assert.Empty(t, s.findPendingItems(t.Context()))
	assert.Empty(t, extractor.ExtractCalls())
}

func TestScheduler_StartupScoresItemsWithExtractionDisabled(t *testing.T) {
	repos := setupTestRepos(t)
	item := createPendingItem(t, repos, 1, "")
	scored := createPendingItem(t, repos, 2, "")
	require.NoError(t, repos.Item.UpdateItemClassification(t.Context(), scored.ID, &domain.Classification{Score: 5}))
	classifier := newFailingClassifier()
	s := newRepoScheduler(repos, nil, classifier)

	processPending(t, s, s.findPendingItems(t.Context()))

	assert.Equal(t, map[string][]string{item.GUID: {"feed content"}}, classifiedContents(classifier))
}

func TestScheduler_StartupKeepsTextSavedAfterSnapshot(t *testing.T) {
	repos := setupTestRepos(t)
	item := createPendingItem(t, repos, 1, "")
	extractor, classifier := newTextExtractor("new text"), newFailingClassifier()
	s := newRepoScheduler(repos, extractor, classifier)

	pending := s.findPendingItems(t.Context())
	require.Equal(t, []int64{item.ID}, pending)
	require.NoError(t, repos.Item.UpdateItemExtraction(t.Context(), item.ID, &domain.ExtractedContent{PlainText: "saved text"}))
	processPending(t, s, pending)

	assert.Empty(t, extractor.ExtractCalls())
	assert.Equal(t, map[string][]string{item.GUID: {"saved text"}}, classifiedContents(classifier))
}

func TestScheduler_StartupSkipsItemsProcessedAfterSnapshot(t *testing.T) {
	repos := setupTestRepos(t)
	done := createPendingItem(t, repos, 1, "")
	noText := createPendingItem(t, repos, 2, "")
	extractor, classifier := newTextExtractor("new text"), newFailingClassifier()
	s := newRepoScheduler(repos, extractor, classifier)

	pending := s.findPendingItems(t.Context())
	require.Len(t, pending, 2)
	require.NoError(t, repos.Item.UpdateItemExtraction(t.Context(), done.ID, &domain.ExtractedContent{PlainText: "saved text"}))
	for _, id := range []int64{done.ID, noText.ID} {
		require.NoError(t, repos.Item.UpdateItemClassification(t.Context(), id, &domain.Classification{Score: 5}))
	}
	processPending(t, s, pending)

	assert.Equal(t, map[string][]string{noText.GUID: {"new text"}}, classifiedContents(classifier))
}

func TestScheduler_StartReadsPendingItemsBeforeFeedUpdate(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{
		GetFeedsFunc: func(context.Context, bool) ([]domain.Feed, error) { return nil, nil },
	}
	itemManager := &mocks.ItemManagerMock{}
	setupBasicItemManagerMocks(itemManager)
	var feedReads []int
	readIDs := func(context.Context) ([]int64, error) {
		time.Sleep(50 * time.Millisecond)
		feedReads = append(feedReads, len(feedManager.GetFeedsCalls()))
		return nil, nil
	}
	itemManager.GetUnclassifiedItemIDsFunc = readIDs
	itemManager.GetItemIDsNeedingExtractionFunc = readIDs
	itemManager.DeleteOldItemsFunc = func(context.Context, time.Duration, float64) (int64, error) { return 0, nil }

	s := NewScheduler(Params{FeedManager: feedManager, ItemManager: itemManager,
		Extractor: newTextExtractor("text"), UpdateInterval: time.Hour, CleanupInterval: time.Hour, MaxWorkers: 1})
	s.Start(t.Context())
	s.Stop()

	assert.Equal(t, []int{0, 0}, feedReads)
	assert.NotEmpty(t, feedManager.GetFeedsCalls())
}

func TestScheduler_ProcessExistingItemsStopsWhileQueueing(t *testing.T) {
	loaded := make(chan struct{})
	itemManager := &mocks.ItemManagerMock{
		GetItemWithExtractedContentFunc: func(_ context.Context, id int64) (*domain.Item, error) {
			close(loaded)
			return &domain.Item{ID: id}, nil
		},
	}
	s := &Scheduler{itemManager: itemManager}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	s.wg.Add(1)
	go func() {
		defer close(done)
		s.processExistingItems(ctx, make(chan domain.Item), []int64{1})
	}()

	<-loaded
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("startup processing did not stop")
	}
}

// processExistingItems sends to the same channel, a close here would make it panic.
func TestScheduler_FeedUpdateWorkerKeepsSharedChannelOpen(t *testing.T) {
	feedManager := &mocks.FeedManagerMock{
		GetFeedsFunc: func(context.Context, bool) ([]domain.Feed, error) { return nil, nil },
	}
	s := NewScheduler(Params{FeedManager: feedManager, UpdateInterval: time.Hour, MaxWorkers: 1})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	processCh := make(chan domain.Item, 1)
	s.wg.Add(1)
	s.feedUpdateWorker(ctx, processCh)

	assert.NotPanics(t, func() { processCh <- domain.Item{ID: 1} })
}

func setupTestRepos(t *testing.T) *repository.Repositories {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "test.db") + "?mode=rwc&_txlock=immediate"
	repos, err := repository.NewRepositories(t.Context(), repository.Config{DSN: dsn, MaxOpenConns: 1})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, repos.Close()) })
	require.NoError(t, repos.Feed.CreateFeed(t.Context(), &domain.Feed{URL: "http://example.com/feed", Title: "feed"}))
	return repos
}

func createPendingItem(t *testing.T, repos *repository.Repositories, n int, savedText string) *domain.Item {
	t.Helper()
	item := &domain.Item{
		FeedID: 1, GUID: fmt.Sprintf("guid-%d", n), Title: fmt.Sprintf("title %d", n),
		Link: fmt.Sprintf("http://example.com/%d", n), Content: "feed content", Published: time.Now(),
	}
	require.NoError(t, repos.Item.CreateItem(t.Context(), item))
	if savedText != "" {
		require.NoError(t, repos.Item.UpdateItemExtraction(t.Context(), item.ID, &domain.ExtractedContent{PlainText: savedText}))
	}
	return item
}

func newRepoScheduler(repos *repository.Repositories, extractor Extractor, classifier Classifier) *Scheduler {
	return NewScheduler(Params{
		FeedManager: repos.Feed, ItemManager: repos.Item, ClassificationManager: repos.Classification,
		SettingManager: repos.Setting, Parser: &mocks.ParserMock{}, Extractor: extractor, Classifier: classifier,
		UpdateInterval: time.Hour, MaxWorkers: 1,
		RetryAttempts: 2, RetryInitialDelay: time.Millisecond, RetryMaxDelay: time.Millisecond,
	})
}

func processPending(t *testing.T, s *Scheduler, pending []int64) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	processCh := make(chan domain.Item, defaultChannelBufferSize)
	s.wg.Add(1)
	go func() {
		defer close(processCh)
		s.processExistingItems(ctx, processCh, pending)
	}()
	s.feedProcessor.ProcessingWorker(ctx, processCh)
	require.NoError(t, ctx.Err(), "startup processing did not finish")
}

func newTextExtractor(text string) *mocks.ExtractorMock {
	return &mocks.ExtractorMock{
		ExtractFunc: func(context.Context, string) (*content.ExtractResult, error) {
			return &content.ExtractResult{Content: text, RichContent: text}, nil
		},
	}
}

func newFailingClassifier() *mocks.ClassifierMock {
	return &mocks.ClassifierMock{
		ClassifyItemsFunc: func(context.Context, llm.ClassifyRequest) ([]domain.Classification, error) {
			return nil, errors.New("llm is down")
		},
	}
}

func classifiedContents(classifier *mocks.ClassifierMock) map[string][]string {
	res := map[string][]string{}
	for _, call := range classifier.ClassifyItemsCalls() {
		for _, a := range call.Req.Articles {
			res[a.GUID] = append(res[a.GUID], a.Content)
		}
	}
	return res
}
