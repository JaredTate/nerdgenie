package contract

import (
	"context"
	"time"
)

// MemoryHintLines is how many lines of memory ride along at the end of every
// prompt. Three is enough to be useful and small enough to be free.
const MemoryHintLines = 3

// Fact is one thing the agent knows, with where it learned it and when.
// Nothing is ever deleted: a new fact supersedes an old one, and the old one
// stays searchable.
type Fact struct {
	// ID identifies the fact.
	ID string
	// Text is the fact itself, in plain words.
	Text string
	// Source says where it came from, such as a file, a website, or the user.
	Source string
	// Recorded is when it was written down.
	Recorded time.Time
	// Supersedes is the id of the fact this one replaces, or empty.
	Supersedes string
	// Kind says which file a new fact belongs in: "user" or "feedback" routes to
	// USER.md, while empty or "world" routes to MEMORY.md.
	Kind string
}

// Episode is one deterministic receipt of a finished, stopped, or failed task
// or job: what was asked, which folder and files it touched, which local ports
// it served, and a short summary. One row per task or job keeps recall accurate
// across hours, days, and months without bloating the prompt.
type Episode struct {
	// ID is the task number ("17") or job id ("j2").
	ID string
	// Kind is "task" or "job".
	Kind string
	// JobID is the parent job id when this task ran inside a job, or empty.
	JobID string
	// Status is done, stopped, or failed.
	Status string
	// Ask is what the user asked for.
	Ask string
	// Summary is a concise description of what happened.
	Summary string
	// Aliases are extra search terms (such as "cessna 172, flight sim").
	Aliases string
	// ProjectFolder is the absolute folder where the real work happened.
	ProjectFolder string
	// Files are the absolute paths created or modified during the episode.
	Files []string
	// Ports are localhost addresses or port numbers associated with the work.
	Ports []string
	// ReplyExcerpt is a bounded snippet of the final reply sent to the user.
	ReplyExcerpt string
	// Substantive marks real work (file edits, tool calls, or a job) as opposed
	// to a trivial zero-edit reply.
	Substantive bool
	// Automated marks unattended or scheduled work so human work ranks above it.
	Automated bool
	// StartedAt is when the episode began.
	StartedAt time.Time
	// EndedAt is when the episode ended.
	EndedAt time.Time
}

// EpisodeStore is the optional receipt storage implemented by real memory so
// the loop and recall tools can record and read durable task and job receipts.
type EpisodeStore interface {
	// UpsertEpisode writes or updates one episode receipt and indexes it for search.
	UpsertEpisode(ctx context.Context, episode Episode) error
	// RecentEpisodes returns up to limit newest episodes, optionally skipping trivial ones.
	RecentEpisodes(ctx context.Context, limit int, substantiveOnly bool) ([]Episode, error)
	// GetEpisode returns one episode receipt by its task number or job id.
	GetEpisode(ctx context.Context, id string) (Episode, error)
}

// SearchOptions filters and bounds a rich memory search across facts, notes,
// episodes, and past messages.
type SearchOptions struct {
	// Query is the search text; empty lists the newest items in the window.
	Query string
	// Since is the inclusive start of a time window, or zero for unbounded.
	Since time.Time
	// Until is the inclusive end of a time window, or zero for unbounded.
	Until time.Time
	// Limit is the maximum number of results to return.
	Limit int
}

// RichSearch is the optional time-filtered, AND-to-OR search implemented by
// real memory for the forgiving memory tool.
type RichSearch interface {
	// SearchFiltered finds matches inside an optional time window.
	SearchFiltered(ctx context.Context, options SearchOptions) ([]Fact, error)
}

// Memory is what the agent knows across tasks: two files with hard size limits,
// a folder for anything larger, and a full-text index over all of it plus every
// past message.
type Memory interface {
	// Search finds what matches a query, the best match first and, among matches
	// that score the same, the newest first, up to a limit; a query with no words
	// in it returns the newest.
	Search(ctx context.Context, query string, limit int) ([]Fact, error)
	// Get returns one fact by its id.
	Get(ctx context.Context, id string) (Fact, error)
	// Save writes a batch of facts in one atomic step.
	Save(ctx context.Context, facts []Fact) error
	// Hint returns up to MemoryHintLines lines for the end of the prompt, and
	// returns nothing when nothing matches.
	Hint(ctx context.Context, query string) ([]string, error)
}
