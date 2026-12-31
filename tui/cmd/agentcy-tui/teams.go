package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/witseko/agentcy/internal/paths"
)

// teamsFilename is the name of the saved teams file inside the data directory.
const teamsFilename = "teams.json"

// The limits of the saved teams file.
const (
	maxTeams      = 32
	maxTeamsBytes = 65_536
)

// The errors of the saved teams store. None of them repeats the file content.
var (
	errTeamsInvalid  = errors.New("the saved teams file is not valid")
	errTeamsUnsafe   = errors.New("the saved teams file must be a private file with mode 0600")
	errTeamsDisabled = errors.New("saved teams are not available")
)

// savedWorker is one worker of a saved team. An empty Plugin means the worker joins by
// pasted prompt.
type savedWorker struct {
	Name   string `json:"name"`
	Plugin string `json:"plugin,omitempty"`
}

// savedTeam is a lead name and its workers, in form order.
type savedTeam struct {
	Lead    string        `json:"lead"`
	Workers []savedWorker `json:"workers"`
}

// teamBook is the content of teams.json: the saved teams by name and the default team's
// name ("" for none).
type teamBook struct {
	Default string               `json:"default"`
	Teams   map[string]savedTeam `json:"teams"`
}

// newTeamBook returns an empty book.
func newTeamBook() *teamBook {
	return &teamBook{Teams: map[string]savedTeam{}}
}

// cloneBook returns an independent copy of book, so a caller cannot change the cached
// value of the loader.
func cloneBook(book *teamBook) *teamBook {
	copied := &teamBook{Default: book.Default, Teams: make(map[string]savedTeam, len(book.Teams))}
	for name, team := range book.Teams {
		copied.Teams[name] = savedTeam{Lead: team.Lead, Workers: slices.Clone(team.Workers)}
	}
	return copied
}

// teamNames returns the names of the saved teams in sorted order, for stable display.
func teamNames(book *teamBook) []string {
	names := make([]string, 0, len(book.Teams))
	for name := range book.Teams {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// teamStore reads and writes teams.json. A store with an empty path is disabled: load
// gives an empty book and save returns errTeamsDisabled.
type teamStore struct {
	path string
	file *paths.PrivateConfigFile[*teamBook]
}

// newTeamStore returns the store of teams.json inside dataDir. An empty dataDir gives a
// disabled store.
func newTeamStore(dataDir string) teamStore {
	if dataDir == "" {
		return teamStore{}
	}
	path := filepath.Join(dataDir, teamsFilename)
	return teamStore{
		path: path,
		file: paths.NewPrivateConfigFile(path, maxTeamsBytes, errTeamsUnsafe, errTeamsInvalid, parseTeams),
	}
}

// load returns a copy of the saved teams. A disabled store or a missing file gives an
// empty book.
func (store teamStore) load() (*teamBook, error) {
	if store.path == "" {
		return newTeamBook(), nil
	}
	book, err := store.file.Load()
	if err != nil {
		return nil, err
	}
	if book == nil {
		return newTeamBook(), nil
	}
	return cloneBook(book), nil
}

// save replaces teams.json with book, private to the user. It refuses an invalid book
// before touching the file, so the stored file stays readable.
func (store teamStore) save(book *teamBook) error {
	if store.path == "" {
		return errTeamsDisabled
	}
	normalized, err := normalizeAndValidateBook(book)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return errTeamsInvalid
	}
	data = append(data, '\n')
	if len(data) > maxTeamsBytes {
		return errTeamsInvalid
	}
	return paths.WritePrivateFile(store.path, data)
}

// parseTeams decodes and validates teams.json. Every problem returns errTeamsInvalid so
// hand-edited file content never leaks into error messages.
func parseTeams(data []byte) (*teamBook, error) {
	if len(data) > maxTeamsBytes {
		return nil, errTeamsInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	book := newTeamBook()
	if err := decoder.Decode(book); err != nil {
		return nil, errTeamsInvalid
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errTeamsInvalid
	}
	return normalizeAndValidateBook(book)
}

// normalizeAndValidateBook checks every team name, member name, plugin name, limit, and
// default reference, returning a copy with non-nil maps and worker slices.
func normalizeAndValidateBook(book *teamBook) (*teamBook, error) {
	if book == nil || len(book.Teams) > maxTeams {
		return nil, errTeamsInvalid
	}
	normalized := &teamBook{
		Default: book.Default,
		Teams:   make(map[string]savedTeam, len(book.Teams)),
	}
	for name, team := range book.Teams {
		if !validName(name) || !validTeam(team) {
			return nil, errTeamsInvalid
		}
		workers := team.Workers
		if workers == nil {
			workers = []savedWorker{}
		} else {
			workers = slices.Clone(workers)
		}
		normalized.Teams[name] = savedTeam{Lead: team.Lead, Workers: workers}
	}
	if normalized.Default != "" {
		if _, found := normalized.Teams[normalized.Default]; !found {
			return nil, errTeamsInvalid
		}
	}
	return normalized, nil
}

// validTeam checks one team's lead, worker count, worker entries, and name uniqueness.
func validTeam(team savedTeam) bool {
	if !validName(team.Lead) || len(team.Workers) > maxWorkers {
		return false
	}
	names := make([]string, 0, 1+len(team.Workers))
	names = append(names, team.Lead)
	for _, worker := range team.Workers {
		if !validName(worker.Name) {
			return false
		}
		if worker.Plugin != "" && !validName(worker.Plugin) {
			return false
		}
		names = append(names, worker.Name)
	}
	return checkNames(names) == nil
}

// validName accepts 1 to maxNameLength code points without control characters, so a
// hand-edited file cannot put terminal escape sequences on the screen.
func validName(text string) bool {
	length := utf8.RuneCountInString(text)
	return length >= 1 && length <= maxNameLength && !strings.ContainsFunc(text, unicode.IsControl)
}
