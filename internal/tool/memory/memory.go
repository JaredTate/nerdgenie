package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/tool/loose"
)

// The three things one call can ask for.
const (
	// ActionSearch finds facts, notes, episodes, and past messages.
	ActionSearch = "search"
	// ActionGet brings one fact, note, message, or episode back by its name.
	ActionGet = "get"
	// ActionSave writes one fact down into MEMORY.md or USER.md.
	ActionSave = "save"
)

// MaxFound is how many facts one search brings back. A model that cannot use ten
// will not do better with a hundred.
const MaxFound = 10

// Settings is what the memory tool needs to do its work.
type Settings struct {
	// Memory is what the agent knows across tasks.
	Memory contract.Memory
	// Clock supplies the current time for relative date filters such as "yesterday".
	Clock contract.Clock
}

// input is what the model writes when it calls this tool.
type input struct {
	// Action is search, get, or save.
	Action string
	// Query is the words to search for, or empty to browse recent items.
	Query string
	// When is an optional date or relative time filter.
	When string
	// Name is the id of one fact, note, message, or episode.
	Name string
	// Text is the fact to write down, for save.
	Text string
	// Source is where the fact came from, for save.
	Source string
	// Kind routes a new fact to MEMORY.md or USER.md.
	Kind string
	// Supersedes is the id of an older fact replaced by this save.
	Supersedes string
}

// Tool is the memory tool.
type Tool struct {
	settings Settings
}

// New returns the memory tool.
func New(settings Settings) *Tool {
	return &Tool{settings: settings}
}

// Spec is what the model is told about this tool.
func (tool *Tool) Spec() contract.ToolSpec {
	return contract.ToolSpec{
		Name: contract.ToolMemory,
		Description: "Searches or browses facts, past tasks, and messages (with optional when filter), " +
			"gets one item by name, or saves a fact to memory or user preferences. " +
			"Use read for a file and search for a folder.",
		Fields: []contract.ToolField{
			{Name: "action", Type: "string", Description: "One of search, get, or save.", Required: true},
			{Name: "query", Type: "string", Description: "Words to search for, or empty to browse recent items."},
			{Name: "when", Type: "string", Description: "Optional time filter such as today, yesterday, 7d, or YYYY-MM-DD."},
			{Name: "name", Type: "string", Description: "The id of one fact, note, message, or episode, for get."},
			{Name: "text", Type: "string", Description: "The fact to write down, for save."},
			{Name: "source", Type: "string", Description: "Where the fact came from, for save."},
			{Name: "kind", Type: "string", Description: "Optional target file for save: world (MEMORY.md) or user (USER.md)."},
			{Name: "supersedes", Type: "string", Description: "Optional id of an older fact this save replaces."},
		},
		Classes: []contract.PermissionClass{contract.ClassRead, contract.ClassWrite},
	}
}

// Run does what the call asks for, through the memory behind the contract.
func (tool *Tool) Run(ctx context.Context, written json.RawMessage) (contract.ToolOutput, error) {
	asked, err := readInput(written)
	if err != nil {
		return contract.ToolOutput{}, err
	}
	if tool.settings.Memory == nil {
		return contract.ToolOutput{}, errors.New("this tool has no memory behind it, so wire the memory in before using it")
	}
	switch asked.Action {
	case ActionSearch:
		return tool.search(ctx, asked)
	case ActionGet:
		return tool.get(ctx, asked.Name)
	default:
		return tool.save(ctx, asked)
	}
}

// search finds matching items (with optional time-window filtering) and writes
// them out as compact lines.
func (tool *Tool) search(ctx context.Context, asked input) (contract.ToolOutput, error) {
	now := time.Now()
	if tool.settings.Clock != nil {
		now = tool.settings.Clock.Now()
	}
	since, until, hasWindow := parseWhenWindow(asked.When, now)

	var found []contract.Fact
	var err error
	if rich, ok := tool.settings.Memory.(contract.RichSearch); ok {
		found, err = rich.SearchFiltered(ctx, contract.SearchOptions{
			Query: asked.Query,
			Since: since,
			Until: until,
			Limit: MaxFound,
		})
	} else {
		found, err = tool.settings.Memory.Search(ctx, asked.Query, MaxFound)
		if err == nil && hasWindow {
			found = filterFactsByWindow(found, since, until)
		}
	}
	if err != nil {
		return contract.ToolOutput{}, fmt.Errorf("cannot search memory for %q: %w", asked.Query, err)
	}
	if len(found) == 0 {
		return contract.ToolOutput{Text: "nothing in memory matches those words\n"}, nil
	}
	written := &strings.Builder{}
	for _, fact := range found {
		written.WriteString(factAsLine(fact))
	}
	return contract.ToolOutput{Text: written.String()}, nil
}

// filterFactsByWindow filters facts in memory when backed by a simple fake
// store that does not implement contract.RichSearch.
func filterFactsByWindow(facts []contract.Fact, since time.Time, until time.Time) []contract.Fact {
	kept := make([]contract.Fact, 0, len(facts))
	for _, fact := range facts {
		if !since.IsZero() && fact.Recorded.Before(since) {
			continue
		}
		if !until.IsZero() && fact.Recorded.After(until) {
			continue
		}
		kept = append(kept, fact)
	}
	return kept
}

// get brings one fact, note, message, or episode back by its name.
func (tool *Tool) get(ctx context.Context, name string) (contract.ToolOutput, error) {
	fact, err := tool.settings.Memory.Get(ctx, name)
	if err != nil {
		return contract.ToolOutput{}, fmt.Errorf("cannot get the fact %q: %w", name, err)
	}
	return contract.ToolOutput{Text: factAsLine(fact)}, nil
}

// save writes one fact down with its source, optional target file kind, and
// optional superseded id.
func (tool *Tool) save(ctx context.Context, asked input) (contract.ToolOutput, error) {
	fact := contract.Fact{
		Text:       asked.Text,
		Source:     asked.Source,
		Kind:       asked.Kind,
		Supersedes: asked.Supersedes,
	}
	if err := tool.settings.Memory.Save(ctx, []contract.Fact{fact}); err != nil {
		return contract.ToolOutput{}, fmt.Errorf("cannot write the fact down: %w", err)
	}
	return contract.ToolOutput{Text: fmt.Sprintf("written down, from %s\n", asked.Source)}, nil
}

// factAsLine is one fact as the model reads it: its name, its words, and where
// it came from.
func factAsLine(fact contract.Fact) string {
	return fmt.Sprintf("%s: %s (from %s, %s)\n", fact.ID, oneLine(fact.Text), fact.Source,
		fact.Recorded.Format("2006-01-02"))
}

// readInput reads the model's arguments forgivingly through loose.Read and
// refuses anything this tool cannot act on with a plain-English message.
func readInput(written json.RawMessage) (input, error) {
	fields, err := loose.Read(written, "an action")
	if err != nil {
		return input{}, err
	}
	rawAction, _ := fields.Text("action", "op", "command")
	query, _ := fields.Text("query", "q", "search", "keywords", "topic")
	when, _ := fields.Text("when", "date", "timeframe", "since", "period")
	name, _ := fields.Text("name", "id", "key", "episode", "fact_id")
	text, _ := fields.Text("text", "fact", "content", "value", "note")
	source, _ := fields.Text("source", "from", "origin")
	kind, _ := fields.Text("kind", "type", "scope")
	supersedes, _ := fields.Text("supersedes", "replaces", "old_id")
	if wrong := fields.Wrong(); wrong != nil {
		return input{}, wrong
	}

	asked := input{
		Action:     normalizeAction(rawAction),
		Query:      strings.TrimSpace(query),
		When:       strings.TrimSpace(when),
		Name:       strings.TrimSpace(name),
		Text:       strings.TrimSpace(text),
		Source:     strings.TrimSpace(source),
		Kind:       strings.TrimSpace(kind),
		Supersedes: strings.TrimSpace(supersedes),
	}
	switch asked.Action {
	case ActionSearch:
		return asked, nil
	case ActionGet:
		if asked.Name == "" {
			return input{}, errors.New("this call names no fact, so give the name of the fact to bring back")
		}
	case ActionSave:
		if asked.Text == "" {
			return input{}, errors.New("this call has no fact in it, so write the fact to remember in one line")
		}
		if asked.Source == "" {
			return input{}, errors.New("this fact carries no source, so say where it came from, such as the user or a file")
		}
	default:
		return input{}, fmt.Errorf("the action %q is not one this tool knows, so use search, get, or save", rawAction)
	}
	return asked, nil
}

// normalizeAction maps common model synonyms onto search, get, or save.
func normalizeAction(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ActionSearch, "find", "list", "recent", "browse":
		return ActionSearch
	case ActionGet, "read", "open", "show":
		return ActionGet
	case ActionSave, "write", "remember", "add", "store":
		return ActionSave
	default:
		return strings.ToLower(strings.TrimSpace(raw))
	}
}

// oneLine puts text on a single line, because a fact keeps one line.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
