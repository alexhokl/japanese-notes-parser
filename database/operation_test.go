package database_test

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/alexhokl/japanese-notes-parser/database"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newTestDB(t *testing.T, migrate bool) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: database.NewCustomLogger()})
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if migrate {
		if err := database.AutoMigrate(db); err != nil {
			t.Fatalf("failed to migrate database: %v", err)
		}
	}
	return db
}

func TestStringArrayValue(t *testing.T) {
	tests := []struct {
		input    database.StringArray
		expected string
	}{
		{
			input:    nil,
			expected: "null",
		},
		{
			input:    database.StringArray{},
			expected: "[]",
		},
		{
			input:    database.StringArray{"teacher", "master"},
			expected: `["teacher","master"]`,
		},
	}

	for _, test := range tests {
		t.Run(test.expected, func(t *testing.T) {
			actual, err := test.input.Value()
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if actual != test.expected {
				t.Errorf("expected %s, got %v", test.expected, actual)
			}
		})
	}
}

func TestStringArrayScan(t *testing.T) {
	tests := []struct {
		name        string
		input       interface{}
		expected    database.StringArray
		expectError bool
	}{
		{
			name:     "array",
			input:    `["teacher","master"]`,
			expected: database.StringArray{"teacher", "master"},
		},
		{
			name:     "empty array",
			input:    `[]`,
			expected: database.StringArray{},
		},
		{
			name:        "not a string",
			input:       []byte(`["teacher"]`),
			expectError: true,
		},
		{
			name:        "invalid JSON",
			input:       `[teacher`,
			expectError: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var actual database.StringArray
			err := actual.Scan(test.input)
			if test.expectError {
				if err == nil {
					t.Errorf("expected an error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if !reflect.DeepEqual(actual, test.expected) {
				t.Errorf("expected %v, got %v", test.expected, actual)
			}
		})
	}
}

func TestUpsert(t *testing.T) {
	tests := []struct {
		name     string
		existing []*database.Entry
		input    *database.Entry
		expected []database.Entry
	}{
		{
			name:  "new kana entry",
			input: &database.Entry{Kana: "テレビ", English: []string{"television"}, Labels: []string{"N5", "Nouns"}},
			expected: []database.Entry{
				{Kana: "テレビ", English: []string{"television"}, Labels: []string{"N5", "Nouns"}},
			},
		},
		{
			name: "existing kana entry",
			existing: []*database.Entry{
				{Kana: "テレビ", English: []string{"TV"}, Labels: []string{"N4", "Nouns"}},
			},
			input: &database.Entry{Kana: "テレビ", English: []string{"television"}, Labels: []string{"N5", "Nouns"}},
			expected: []database.Entry{
				{Kana: "テレビ", English: []string{"television"}, Labels: []string{"N5", "Nouns"}},
			},
		},
		{
			name:  "new kanji entry",
			input: &database.Entry{Kanji: "先生", Kana: "せんせい", English: []string{"teacher", "master"}, Labels: []string{"N5", "Nouns"}, LinkedKanji: "先"},
			expected: []database.Entry{
				{Kanji: "先生", Kana: "せんせい", English: []string{"teacher", "master"}, Labels: []string{"N5", "Nouns"}, LinkedKanji: "先"},
			},
		},
		{
			name: "existing kanji entry",
			existing: []*database.Entry{
				{Kanji: "先生", Kana: "せんせい", English: []string{"teacher"}, Labels: []string{"N4", "Nouns"}},
			},
			input: &database.Entry{Kanji: "先生", Kana: "せんせい", English: []string{"teacher", "master"}, Labels: []string{"N5", "Nouns"}},
			expected: []database.Entry{
				{Kanji: "先生", Kana: "せんせい", English: []string{"teacher", "master"}, Labels: []string{"N5", "Nouns"}},
			},
		},
		{
			name: "different kanji entry",
			existing: []*database.Entry{
				{Kanji: "母", Kana: "はは", English: []string{"mother"}, Labels: []string{"N5", "Nouns"}},
			},
			input: &database.Entry{Kanji: "先生", Kana: "せんせい", English: []string{"teacher"}, Labels: []string{"N5", "Nouns"}},
			expected: []database.Entry{
				{Kanji: "母", Kana: "はは", English: []string{"mother"}, Labels: []string{"N5", "Nouns"}},
				{Kanji: "先生", Kana: "せんせい", English: []string{"teacher"}, Labels: []string{"N5", "Nouns"}},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := newTestDB(t, true)
			for _, e := range test.existing {
				if err := db.Create(e).Error; err != nil {
					t.Fatalf("failed to seed entry: %v", err)
				}
			}

			if err := database.Upsert(db, test.input); err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			var actual []database.Entry
			if err := db.Order("id").Find(&actual).Error; err != nil {
				t.Fatalf("failed to read entries: %v", err)
			}
			if len(actual) != len(test.expected) {
				t.Fatalf("expected %d entries, got %d", len(test.expected), len(actual))
			}
			for i, expected := range test.expected {
				a := actual[i]
				if a.Kanji != expected.Kanji {
					t.Errorf("expected kanji %s, got %s", expected.Kanji, a.Kanji)
				}
				if a.Kana != expected.Kana {
					t.Errorf("expected kana %s, got %s", expected.Kana, a.Kana)
				}
				if !reflect.DeepEqual(a.English, expected.English) {
					t.Errorf("expected english %v, got %v", expected.English, a.English)
				}
				if !reflect.DeepEqual(a.Labels, expected.Labels) {
					t.Errorf("expected labels %v, got %v", expected.Labels, a.Labels)
				}
				if a.LinkedKanji != expected.LinkedKanji {
					t.Errorf("expected linked kanji %s, got %s", expected.LinkedKanji, a.LinkedKanji)
				}
			}
		})
	}
}

func TestUpsertWithoutTable(t *testing.T) {
	tests := []struct {
		name  string
		input *database.Entry
	}{
		{
			name:  "kana entry",
			input: &database.Entry{Kana: "テレビ"},
		},
		{
			name:  "kanji entry",
			input: &database.Entry{Kanji: "先生", Kana: "せんせい"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := newTestDB(t, false)
			err := database.Upsert(db, test.input)
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if errors.Is(err, gorm.ErrRecordNotFound) {
				t.Errorf("expected an error other than record not found, got %v", err)
			}
		})
	}
}

func TestListPartsOfSpeech(t *testing.T) {
	tests := []struct {
		name     string
		entries  []*database.Entry
		expected []string
	}{
		{
			name:     "no entries",
			expected: nil,
		},
		{
			name: "distinct labels",
			entries: []*database.Entry{
				{Kanji: "母", Labels: []string{"N5", "Nouns"}},
				{Kanji: "先生", Labels: []string{"N5", "Nouns"}},
				{Kanji: "高い", Labels: []string{"N5", "Adjectives (い)"}},
				{Kana: "テレビ", Labels: []string{"N4", "Nouns"}},
			},
			expected: []string{"Adjectives (い)", "N4", "N5", "Nouns"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := newTestDB(t, true)
			for _, e := range test.entries {
				if err := db.Create(e).Error; err != nil {
					t.Fatalf("failed to seed entry: %v", err)
				}
			}

			actual, err := database.ListPartsOfSpeech(db)
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			sort.Strings(actual)
			if !reflect.DeepEqual(actual, test.expected) {
				t.Errorf("expected %v, got %v", test.expected, actual)
			}
		})
	}
}

func TestListPartsOfSpeechWithoutTable(t *testing.T) {
	db := newTestDB(t, false)
	if _, err := database.ListPartsOfSpeech(db); err == nil {
		t.Error("expected an error, got nil")
	}
}

func TestCustomLogger(t *testing.T) {
	l := database.NewCustomLogger()
	if l.Interface == nil {
		t.Fatal("expected an underlying logger, got nil")
	}

	silent := l.LogMode(logger.Silent)
	if _, ok := silent.(*database.CustomLogger); !ok {
		t.Errorf("expected *database.CustomLogger, got %T", silent)
	}

	tests := []struct {
		name string
		err  error
	}{
		{name: "no error", err: nil},
		{name: "record not found", err: gorm.ErrRecordNotFound},
		{name: "other error", err: errors.New("boom")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			called := false
			l.Trace(context.Background(), time.Now(), func() (string, int64) {
				called = true
				return "SELECT 1", 1
			}, test.err)
			if called {
				t.Error("expected the SQL callback not to be called")
			}
		})
	}
}
