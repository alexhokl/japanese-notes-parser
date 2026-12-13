package cmd

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/alexhokl/japanese-notes-parser/database"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const sampleNotes = `# Vocabulary

## N5

### Nouns

- 先生 (せんせい) - teacher / master
  * 先 (さき) - ahead
- テレビ - television
  shown at home

### Adjectives (い)

- 高い (たかい) - expensive / tall
`

// captureStdout runs fn and returns what it wrote to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	original := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = original }()

	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()

	fn()

	_ = w.Close()
	return <-done
}

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write %s: %v", path, err)
	}
}

func openDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: database.NewCustomLogger()})
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func readEntries(t *testing.T, path string) []database.Entry {
	t.Helper()
	var entries []database.Entry
	if err := openDB(t, path).Order("id").Find(&entries).Error; err != nil {
		t.Fatalf("failed to read entries: %v", err)
	}
	return entries
}

func createDatabase(t *testing.T, notes string) string {
	t.Helper()
	dir := t.TempDir()
	notesPath := filepath.Join(dir, "notes.md")
	dbPath := filepath.Join(dir, "notes.db")
	writeFile(t, notesPath, notes)
	createOpts = createOptions{file: notesPath, database: dbPath}
	t.Cleanup(func() { createOpts = createOptions{} })
	captureStdout(t, func() {
		if err := runCreate(nil, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
	})
	return dbPath
}

func TestParseLines(t *testing.T) {
	tests := []struct {
		name     string
		input    []string
		expected []*database.Entry
	}{
		{
			name:     "no lines",
			input:    nil,
			expected: nil,
		},
		{
			name: "points and sub-points",
			input: []string{
				"## N5",
				"### Nouns",
				"- 先生 (せんせい) - teacher / master",
				"  * 先 (さき) - ahead",
				"- テレビ - television",
			},
			expected: []*database.Entry{
				{Kanji: "先生", Kana: "せんせい", English: []string{"teacher", "master"}, Labels: []string{"N5", "Nouns"}},
				{Kanji: "先", Kana: "さき", English: []string{"ahead"}, Labels: []string{"N5", "Nouns"}, LinkedKanji: "先生"},
				{Kana: "テレビ", English: []string{"television"}, Labels: []string{"N5", "Nouns"}},
			},
		},
		{
			name: "header resets linked kanji",
			input: []string{
				"## N5",
				"### Nouns",
				"- 先生 (せんせい) - teacher",
				"### Verbs",
				"  * 先 (さき) - ahead",
			},
			expected: []*database.Entry{
				{Kanji: "先生", Kana: "せんせい", English: []string{"teacher"}, Labels: []string{"N5", "Nouns"}},
				{Kanji: "先", Kana: "さき", English: []string{"ahead"}, Labels: []string{"N5", "Verbs"}},
			},
		},
		{
			name: "continuation lines",
			input: []string{
				"## N5",
				"### Nouns",
				"- 先生 (せんせい) - teacher / master",
				"  of a school",
				"  in Japan",
				"",
				"- テレビ - television",
			},
			expected: []*database.Entry{
				{Kanji: "先生", Kana: "せんせい", English: []string{"teacher", "master of a school in Japan"}, Labels: []string{"N5", "Nouns"}},
				{Kana: "テレビ", English: []string{"television"}, Labels: []string{"N5", "Nouns"}},
			},
		},
		{
			name: "continuation of entry with empty english",
			input: []string{
				"## N5",
				"### Nouns",
				"- テレビ - ",
				"  television",
				"  at home",
			},
			expected: []*database.Entry{
				{Kana: "テレビ", English: []string{"television at home"}, Labels: []string{"N5", "Nouns"}},
			},
		},
		{
			name: "continuation without previous entry",
			input: []string{
				"## N5",
				"some text",
				"### Nouns",
				"- テレビ - television",
			},
			expected: []*database.Entry{
				{Kana: "テレビ", English: []string{"television"}, Labels: []string{"N5", "Nouns"}},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual, err := ParseLines(test.input)
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if len(actual) != len(test.expected) {
				t.Fatalf("expected %d entries, got %d: %+v", len(test.expected), len(actual), actual)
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
					t.Errorf("expected english %q, got %q", expected.English, a.English)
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

func TestRunCreate(t *testing.T) {
	dbPath := createDatabase(t, sampleNotes)

	entries := readEntries(t, dbPath)
	expectedKanji := []string{"先生", "先", "", "高い"}
	if len(entries) != len(expectedKanji) {
		t.Fatalf("expected %d entries, got %d", len(expectedKanji), len(entries))
	}
	for i, k := range expectedKanji {
		if entries[i].Kanji != k {
			t.Errorf("expected kanji %s, got %s", k, entries[i].Kanji)
		}
	}
	if got := entries[2].English; !reflect.DeepEqual([]string(got), []string{"television shown at home"}) {
		t.Errorf("expected continuation to be appended, got %q", got)
	}
}

func TestRunCreateOverwrite(t *testing.T) {
	dir := t.TempDir()
	notesPath := filepath.Join(dir, "notes.md")
	dbPath := filepath.Join(dir, "notes.db")
	writeFile(t, notesPath, "## N5\n### Nouns\n- テレビ - television\n")
	writeFile(t, dbPath, "stale content")

	createOpts = createOptions{file: notesPath, database: dbPath, overwrite: true}
	t.Cleanup(func() { createOpts = createOptions{} })

	var err error
	output := captureStdout(t, func() { err = runCreate(nil, nil) })
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(output, "has been removed") {
		t.Errorf("expected removal message, got %q", output)
	}
	if entries := readEntries(t, dbPath); len(entries) != 1 {
		t.Errorf("expected 1 entry, got %d", len(entries))
	}
}

func TestRunCreateErrors(t *testing.T) {
	tests := []struct {
		name          string
		setup         func(t *testing.T, dir string) createOptions
		expectedError string
	}{
		{
			name: "input file does not exist",
			setup: func(t *testing.T, dir string) createOptions {
				return createOptions{file: filepath.Join(dir, "missing.md"), database: filepath.Join(dir, "notes.db")}
			},
			expectedError: "does not exist",
		},
		{
			name: "database exists without overwrite",
			setup: func(t *testing.T, dir string) createOptions {
				writeFile(t, filepath.Join(dir, "notes.md"), sampleNotes)
				writeFile(t, filepath.Join(dir, "notes.db"), "")
				return createOptions{file: filepath.Join(dir, "notes.md"), database: filepath.Join(dir, "notes.db")}
			},
			expectedError: "already exists",
		},
		{
			name: "database cannot be opened",
			setup: func(t *testing.T, dir string) createOptions {
				writeFile(t, filepath.Join(dir, "notes.md"), sampleNotes)
				return createOptions{file: filepath.Join(dir, "notes.md"), database: filepath.Join(dir, "missing", "notes.db")}
			},
			expectedError: "failed to open database",
		},
		{
			name: "database cannot be removed",
			setup: func(t *testing.T, dir string) createOptions {
				skipIfPermissionsIgnored(t)
				writeFile(t, filepath.Join(dir, "notes.md"), sampleNotes)
				dbDir := filepath.Join(dir, "readonly")
				if err := os.Mkdir(dbDir, 0700); err != nil {
					t.Fatalf("failed to create directory: %v", err)
				}
				writeFile(t, filepath.Join(dbDir, "notes.db"), "")
				if err := os.Chmod(dbDir, 0500); err != nil {
					t.Fatalf("failed to change permissions: %v", err)
				}
				t.Cleanup(func() { _ = os.Chmod(dbDir, 0700) })
				return createOptions{file: filepath.Join(dir, "notes.md"), database: filepath.Join(dbDir, "notes.db"), overwrite: true}
			},
			expectedError: "failed to delete output database file",
		},
		{
			name: "input file cannot be read",
			setup: func(t *testing.T, dir string) createOptions {
				skipIfPermissionsIgnored(t)
				notesPath := filepath.Join(dir, "notes.md")
				writeFile(t, notesPath, sampleNotes)
				if err := os.Chmod(notesPath, 0000); err != nil {
					t.Fatalf("failed to change permissions: %v", err)
				}
				return createOptions{file: notesPath, database: filepath.Join(dir, "notes.db")}
			},
			expectedError: "failed to read lines from file",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			createOpts = test.setup(t, t.TempDir())
			t.Cleanup(func() { createOpts = createOptions{} })

			var err error
			captureStdout(t, func() { err = runCreate(nil, nil) })
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !strings.Contains(err.Error(), test.expectedError) {
				t.Errorf("expected error containing %q, got %v", test.expectedError, err)
			}
		})
	}
}

func skipIfPermissionsIgnored(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions are not enforced")
	}
}

func TestRunListPartsOfSpeech(t *testing.T) {
	dbPath := createDatabase(t, sampleNotes)

	listPartsOfSpeechOpts = listPartsOfSpeechOptions{database: dbPath}
	t.Cleanup(func() { listPartsOfSpeechOpts = listPartsOfSpeechOptions{} })

	var err error
	output := captureStdout(t, func() { err = runListPartsOfSpeech(nil, nil) })
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	expected := "Adjectives (い)\nNouns\n"
	if output != expected {
		t.Errorf("expected %q, got %q", expected, output)
	}
}

func TestRunListPartsOfSpeechErrors(t *testing.T) {
	tests := []struct {
		name          string
		setup         func(t *testing.T, dir string) string
		expectedError string
	}{
		{
			name: "database does not exist",
			setup: func(t *testing.T, dir string) string {
				return filepath.Join(dir, "missing.db")
			},
			expectedError: "does not exist",
		},
		{
			name: "database without table",
			setup: func(t *testing.T, dir string) string {
				path := filepath.Join(dir, "empty.db")
				writeFile(t, path, "")
				return path
			},
			expectedError: "failed to retrieve parts of speech",
		},
		{
			name: "database cannot be opened",
			setup: func(t *testing.T, dir string) string {
				skipIfPermissionsIgnored(t)
				path := filepath.Join(dir, "unreadable.db")
				writeFile(t, path, "")
				if err := os.Chmod(path, 0000); err != nil {
					t.Fatalf("failed to change permissions: %v", err)
				}
				return path
			},
			expectedError: "failed to open database",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			listPartsOfSpeechOpts = listPartsOfSpeechOptions{database: test.setup(t, t.TempDir())}
			t.Cleanup(func() { listPartsOfSpeechOpts = listPartsOfSpeechOptions{} })

			var err error
			captureStdout(t, func() { err = runListPartsOfSpeech(nil, nil) })
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if !strings.Contains(err.Error(), test.expectedError) {
				t.Errorf("expected error containing %q, got %v", test.expectedError, err)
			}
		})
	}
}

func TestExecute(t *testing.T) {
	dir := t.TempDir()
	notesPath := filepath.Join(dir, "notes.md")
	dbPath := filepath.Join(dir, "notes.db")
	writeFile(t, notesPath, sampleNotes)
	t.Cleanup(func() {
		rootCmd.SetArgs(nil)
		createOpts = createOptions{}
		listPartsOfSpeechOpts = listPartsOfSpeechOptions{}
	})

	tests := []struct {
		name     string
		args     []string
		expected string
	}{
		{
			name:     "create",
			args:     []string{"create", "--file", notesPath, "--database", dbPath},
			expected: "database created\n",
		},
		{
			name:     "list",
			args:     []string{"list"},
			expected: "Please specify the subject to be listed\n",
		},
		{
			name:     "list parts",
			args:     []string{"list", "parts", "--database", dbPath},
			expected: "Adjectives (い)\nNouns\n",
		},
	}

	// sub-tests run in order and depend on the database created by the first one
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rootCmd.SetArgs(test.args)
			output := captureStdout(t, Execute)
			if !strings.HasSuffix(output, test.expected) {
				t.Errorf("expected output ending with %q, got %q", test.expected, output)
			}
		})
	}
}
