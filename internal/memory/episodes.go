package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// maxEpisodeFiles is how many file paths one episode receipt stores so a bulk
// refactor cannot bloat the receipt table or the search index.
const maxEpisodeFiles = 32

// maxEpisodePorts is how many local ports or addresses one episode stores.
const maxEpisodePorts = 12

// maxEpisodeReplyRunes bounds the reply excerpt kept on an episode receipt.
const maxEpisodeReplyRunes = 600

// UpsertEpisode writes or updates one task or job receipt and indexes its
// searchable fields in the unified full-text search table inside one atomic
// database transaction.
func (memory *Memory) UpsertEpisode(ctx context.Context, episode contract.Episode) error {
	cleanID := strings.TrimSpace(episode.ID)
	if cleanID == "" {
		return errors.New("cannot save an episode receipt with no id, so set Episode.ID to the task number or job id")
	}
	episode.ID = cleanID
	normalized := normalizeEpisode(episode, memory.clock.Now())

	memory.writing.Lock()
	defer memory.writing.Unlock()
	if memory.closed {
		return errors.New("cannot save an episode receipt because memory is closed")
	}

	transaction, err := memory.database.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("cannot start saving episode %q: %w", normalized.ID, err)
	}
	defer func() { _ = transaction.Rollback() }()

	if err := writeEpisodeRow(ctx, transaction, normalized); err != nil {
		return err
	}
	if err := indexOneBody(ctx, transaction, indexEntry{
		kind:      episodeEntry,
		reference: normalized.ID,
		source:    episodeSource(normalized),
		recorded:  normalized.EndedAt,
		body:      episodeSearchBody(normalized),
	}); err != nil {
		return err
	}
	if err := transaction.Commit(); err != nil {
		return fmt.Errorf("cannot finish saving episode %q: %w", normalized.ID, err)
	}
	return nil
}

// RecentEpisodes returns up to limit newest episode receipts, newest first.
// When substantiveOnly is true, trivial zero-edit replies are skipped so a
// follow-up still sees the real work that came just before them.
func (memory *Memory) RecentEpisodes(ctx context.Context, limit int, substantiveOnly bool) ([]contract.Episode, error) {
	if limit <= 0 || limit > maxSearchResults {
		limit = maxSearchResults
	}
	statement := episodeSelectColumns + " FROM episodes"
	if substantiveOnly {
		statement += " WHERE substantive = 1"
	}
	statement += " ORDER BY ended_at DESC, rowid DESC LIMIT ?"

	rows, err := memory.database.QueryContext(ctx, statement, limit)
	if err != nil {
		return nil, fmt.Errorf("cannot read recent episodes from memory: %w", err)
	}
	defer rows.Close()

	found := []contract.Episode{}
	for rows.Next() {
		one, err := scanEpisode(rows)
		if err != nil {
			return nil, fmt.Errorf("cannot read one episode row from memory: %w", err)
		}
		found = append(found, one)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("cannot finish reading recent episodes from memory: %w", err)
	}
	return found, nil
}

// GetEpisode returns one episode receipt by its id, accepting either a bare
// task or job id ("17", "j2") or the prefixed search id ("ep:17", "ep:j2").
func (memory *Memory) GetEpisode(ctx context.Context, id string) (contract.Episode, error) {
	bare := strings.TrimPrefix(strings.TrimSpace(id), episodeIDPrefix)
	if bare == "" {
		return contract.Episode{}, errors.New("cannot load an episode with no id, so pass the task number or job id")
	}
	row := memory.database.QueryRowContext(ctx,
		episodeSelectColumns+" FROM episodes WHERE episode_id = ?", bare)
	one, err := scanEpisode(row)
	if errors.Is(err, sql.ErrNoRows) {
		return contract.Episode{}, fmt.Errorf("memory holds no episode with the id %q, so search for it instead", id)
	}
	if err != nil {
		return contract.Episode{}, fmt.Errorf("cannot read episode %q from memory: %w", id, err)
	}
	return one, nil
}

// episodeSelectColumns lists every column of the episodes table in scan order.
const episodeSelectColumns = `SELECT episode_id, kind, job_id, status, ask, summary, aliases,
	project_folder, files_json, ports_json, reply_excerpt, substantive, automated, started_at, ended_at`

// writeEpisodeRow inserts or updates one row in the episodes table.
func writeEpisodeRow(ctx context.Context, transaction runner, episode contract.Episode) error {
	filesJSON, err := json.Marshal(episode.Files)
	if err != nil {
		return fmt.Errorf("cannot encode files for episode %q: %w", episode.ID, err)
	}
	portsJSON, err := json.Marshal(episode.Ports)
	if err != nil {
		return fmt.Errorf("cannot encode ports for episode %q: %w", episode.ID, err)
	}
	_, err = transaction.ExecContext(ctx, `INSERT INTO episodes (
			episode_id, kind, job_id, status, ask, summary, aliases,
			project_folder, files_json, ports_json, reply_excerpt,
			substantive, automated, started_at, ended_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(episode_id) DO UPDATE SET
			kind = excluded.kind,
			job_id = excluded.job_id,
			status = excluded.status,
			ask = excluded.ask,
			summary = CASE WHEN excluded.summary != '' THEN excluded.summary ELSE episodes.summary END,
			aliases = CASE WHEN excluded.aliases != '' THEN excluded.aliases ELSE episodes.aliases END,
			project_folder = CASE WHEN excluded.project_folder != '' THEN excluded.project_folder ELSE episodes.project_folder END,
			files_json = CASE WHEN excluded.files_json != '[]' THEN excluded.files_json ELSE episodes.files_json END,
			ports_json = CASE WHEN excluded.ports_json != '[]' THEN excluded.ports_json ELSE episodes.ports_json END,
			reply_excerpt = CASE WHEN excluded.reply_excerpt != '' THEN excluded.reply_excerpt ELSE episodes.reply_excerpt END,
			substantive = CASE WHEN excluded.substantive = 1 THEN 1 ELSE episodes.substantive END,
			automated = excluded.automated,
			started_at = CASE WHEN episodes.started_at != '' THEN episodes.started_at ELSE excluded.started_at END,
			ended_at = excluded.ended_at`,
		episode.ID, episode.Kind, episode.JobID, episode.Status, episode.Ask,
		episode.Summary, episode.Aliases, episode.ProjectFolder, string(filesJSON),
		string(portsJSON), episode.ReplyExcerpt, boolToInt(episode.Substantive),
		boolToInt(episode.Automated), asStoredTime(episode.StartedAt), asStoredTime(episode.EndedAt))
	if err != nil {
		return fmt.Errorf("cannot write episode %q into memory: %w", episode.ID, err)
	}
	return nil
}

// scanEpisode reads one row from the episodes table into a contract.Episode.
func scanEpisode(source rowScanner) (contract.Episode, error) {
	var episode contract.Episode
	var filesJSON, portsJSON, started, ended string
	var substantive, automated int
	err := source.Scan(
		&episode.ID, &episode.Kind, &episode.JobID, &episode.Status, &episode.Ask,
		&episode.Summary, &episode.Aliases, &episode.ProjectFolder, &filesJSON,
		&portsJSON, &episode.ReplyExcerpt, &substantive, &automated, &started, &ended,
	)
	if err != nil {
		return contract.Episode{}, err
	}
	_ = json.Unmarshal([]byte(filesJSON), &episode.Files)
	_ = json.Unmarshal([]byte(portsJSON), &episode.Ports)
	episode.Substantive = substantive != 0
	episode.Automated = automated != 0
	episode.StartedAt = fromStoredTime(started)
	episode.EndedAt = fromStoredTime(ended)
	return episode, nil
}

// rowScanner matches both *sql.Row and *sql.Rows so one decoder reads either.
type rowScanner interface {
	// Scan reads the columns of one row into destination pointers.
	Scan(into ...any) error
}

// normalizeEpisode bounds strings and slices and fills missing timestamps.
func normalizeEpisode(episode contract.Episode, now time.Time) contract.Episode {
	if episode.Kind == "" {
		episode.Kind = "task"
	}
	if episode.EndedAt.IsZero() {
		episode.EndedAt = now
	}
	if episode.StartedAt.IsZero() {
		episode.StartedAt = episode.EndedAt
	}
	episode.Ask = cutToRunes(oneLine(episode.Ask), 400)
	episode.Summary = cutToRunes(oneLine(episode.Summary), 500)
	episode.Aliases = cutToRunes(oneLine(episode.Aliases), 300)
	episode.ProjectFolder = strings.TrimSpace(episode.ProjectFolder)
	episode.ReplyExcerpt = cutToRunes(oneLine(episode.ReplyExcerpt), maxEpisodeReplyRunes)
	episode.Files = boundUniqueStrings(episode.Files, maxEpisodeFiles)
	episode.Ports = boundUniqueStrings(episode.Ports, maxEpisodePorts)
	return episode
}

// boundUniqueStrings deduplicates non-empty strings up to limit.
func boundUniqueStrings(items []string, limit int) []string {
	if len(items) == 0 {
		return []string{}
	}
	seen := map[string]bool{}
	kept := make([]string, 0, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		kept = append(kept, trimmed)
		if len(kept) >= limit {
			break
		}
	}
	return kept
}

// episodeSource returns a short source label for one episode.
func episodeSource(episode contract.Episode) string {
	if episode.Kind == "job" {
		return "job " + episode.ID
	}
	if episode.JobID != "" {
		return "task " + episode.ID + " (job " + episode.JobID + ")"
	}
	return "task " + episode.ID
}

// episodeSearchBody builds the searchable full-text string for one episode so
// searches by project name, folder, file, port, alias, or reply all hit it.
func episodeSearchBody(episode contract.Episode) string {
	parts := []string{}
	if episode.Ask != "" {
		parts = append(parts, episode.Ask)
	}
	if episode.Summary != "" {
		parts = append(parts, episode.Summary)
	}
	if episode.ProjectFolder != "" {
		parts = append(parts, "folder: "+episode.ProjectFolder)
	}
	if len(episode.Ports) > 0 {
		parts = append(parts, "ports: "+strings.Join(episode.Ports, " "))
	}
	if episode.Aliases != "" {
		parts = append(parts, "aliases: "+episode.Aliases)
	}
	if len(episode.Files) > 0 {
		parts = append(parts, "files: "+strings.Join(episode.Files, " "))
	}
	if episode.ReplyExcerpt != "" {
		parts = append(parts, episode.ReplyExcerpt)
	}
	return strings.Join(parts, " | ")
}

// formatEpisodeDetail renders one full episode receipt for Memory.Get.
func formatEpisodeDetail(episode contract.Episode) string {
	parts := []string{fmt.Sprintf("%s %s (%s)", episode.Kind, episode.ID, episode.Status)}
	if episode.Ask != "" {
		parts = append(parts, "ask: "+episode.Ask)
	}
	if episode.ProjectFolder != "" {
		parts = append(parts, "folder: "+episode.ProjectFolder)
	}
	if len(episode.Ports) > 0 {
		parts = append(parts, "ports: "+strings.Join(episode.Ports, ", "))
	}
	if episode.Summary != "" {
		parts = append(parts, "summary: "+episode.Summary)
	}
	if len(episode.Files) > 0 {
		parts = append(parts, "files: "+strings.Join(episode.Files, ", "))
	}
	if episode.ReplyExcerpt != "" {
		parts = append(parts, "reply: "+episode.ReplyExcerpt)
	}
	return strings.Join(parts, "; ")
}

// boolToInt turns a boolean into SQLite's zero or one integer.
func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
