package loop

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// recordEpisodeReceipt writes a deterministic receipt of this task into memory
// when the configured memory supports episode storage. A write failure is never
// allowed to fail a finished task's report.
func (running *run) recordEpisodeReceipt(ctx context.Context, status contract.RecordStatus, report string) {
	episodes, ok := running.theLoop.options.Memory.(contract.EpisodeStore)
	if !ok || running.number == "" {
		return
	}
	ask := running.task.Message.Text
	summary := running.reviewSummary
	situation := []string{}
	if running.keeper != nil {
		held := running.keeper.Record()
		if held.Goal.Ask != "" {
			ask = held.Goal.Ask
		}
		if summary == "" {
			summary = standingOf(held)
		}
		situation = held.Work.Situation
	}
	if summary == "" {
		summary = firstLine(report)
	}
	folder := inferProjectFolder(running.projectFolder, situation, running.filesChanged)
	portSources := append([]string{report, running.pageAddress}, situation...)
	ports := extractLocalPorts(portSources...)
	jobID := ""
	if running.task.FromJob != nil {
		jobID = running.task.FromJob.JobID
	}
	substantive := len(running.filesChanged) > 0 || folder != "" || running.keeper != nil || running.task.FromJob != nil
	_ = episodes.UpsertEpisode(ctx, contract.Episode{
		ID:            running.number,
		Kind:          "task",
		JobID:         jobID,
		Status:        string(status),
		Ask:           ask,
		Summary:       summary,
		Aliases:       running.reviewAliases,
		ProjectFolder: folder,
		Files:         running.filesChanged,
		Ports:         ports,
		ReplyExcerpt:  report,
		Substantive:   substantive,
		Automated:     running.task.Unattended,
		StartedAt:     running.startedAt,
		EndedAt:       running.theLoop.options.Clock.Now(),
	})
}

// recordJobEpisodeReceipt writes or updates the job-level receipt in memory so
// multi-task jobs remain directly visible to future follow-ups and searches.
func (theLoop *Loop) recordJobEpisodeReceipt(ctx context.Context, jobID string, held contract.Record, status contract.RecordStatus,
	summary string, aliases string, report string, unattended bool, files []string) {
	episodes, ok := theLoop.options.Memory.(contract.EpisodeStore)
	if !ok || jobID == "" {
		return
	}
	if summary == "" {
		summary = standingOf(held)
	}
	folder := inferProjectFolder(projectFolderIn(held), held.Work.Situation, files)
	portSources := []string{report}
	portSources = append(portSources, held.Work.Situation...)
	for _, result := range held.Work.Results {
		portSources = append(portSources, result.Summary)
	}
	_ = episodes.UpsertEpisode(ctx, contract.Episode{
		ID:            jobID,
		Kind:          "job",
		JobID:         jobID,
		Status:        string(status),
		Ask:           held.Goal.Ask,
		Summary:       summary,
		Aliases:       aliases,
		ProjectFolder: folder,
		Files:         files,
		Ports:         extractLocalPorts(portSources...),
		ReplyExcerpt:  report,
		Substantive:   true,
		Automated:     unattended,
		StartedAt:     theLoop.options.Clock.Now(),
		EndedAt:       theLoop.options.Clock.Now(),
	})
}

// inferProjectFolder picks the best absolute project folder from an explicit
// folder, a "project folder:" situation line, or the common directory of edited
// files, never returning "/" or the bare home directory.
func inferProjectFolder(explicit string, situation []string, files []string) string {
	if folder := cleanProjectFolder(explicit); folder != "" {
		return folder
	}
	for _, line := range situation {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "project folder:"); ok {
			if folder := cleanProjectFolder(rest); folder != "" {
				return folder
			}
		}
	}
	return commonFolderOfFiles(files)
}

// cleanProjectFolder trims and normalizes a folder path, dropping "/" and the
// bare user home directory so generic paths do not masquerade as a project.
func cleanProjectFolder(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	cleaned := filepath.Clean(trimmed)
	if !filepath.IsAbs(cleaned) || cleaned == "/" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && cleaned == filepath.Clean(home) {
		return ""
	}
	return cleaned
}

// commonFolderOfFiles returns the deepest directory shared by absolute file
// paths, or empty when there are none or only "/" / $HOME is shared.
func commonFolderOfFiles(files []string) string {
	common := ""
	for _, file := range files {
		cleaned := filepath.Clean(strings.TrimSpace(file))
		if !filepath.IsAbs(cleaned) {
			continue
		}
		folder := filepath.Dir(cleaned)
		if common == "" {
			common = folder
			continue
		}
		for common != "/" && common != "." && !isInsideFolder(folder, common) {
			common = filepath.Dir(common)
		}
	}
	return cleanProjectFolder(common)
}

// isInsideFolder says whether path equals folder or sits underneath it.
func isInsideFolder(path string, folder string) bool {
	if path == folder {
		return true
	}
	return strings.HasPrefix(path, folder+string(filepath.Separator))
}

// extractLocalPorts scans text for localhost or 127.0.0.1 URLs with port
// numbers and returns unique normalized addresses such as "http://localhost:8092".
func extractLocalPorts(texts ...string) []string {
	seenPort := map[string]bool{}
	found := []string{}
	prefixes := []string{"https://localhost:", "https://127.0.0.1:", "http://localhost:", "http://127.0.0.1:", "localhost:", "127.0.0.1:"}
	for _, text := range texts {
		lower := strings.ToLower(text)
		for _, prefix := range prefixes {
			offset := 0
			for offset < len(lower) {
				at := strings.Index(lower[offset:], prefix)
				if at < 0 {
					break
				}
				start := offset + at + len(prefix)
				port := leadingDigits(lower[start:])
				offset = start
				if len(port) < 2 || len(port) > 5 || seenPort[port] {
					continue
				}
				seenPort[port] = true
				address := "http://localhost:" + port
				if strings.HasPrefix(prefix, "https://") {
					address = "https://localhost:" + port
				}
				found = append(found, address)
			}
		}
	}
	return found
}

// leadingDigits returns the leading ASCII digits at the front of text.
func leadingDigits(text string) string {
	end := 0
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	return text[:end]
}
