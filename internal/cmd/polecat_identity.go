package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"github.com/steveyegge/gastown/internal/beads"
	"github.com/steveyegge/gastown/internal/style"
)

var (
	polecatIdentityJSON bool
)

var polecatIdentityCmd = &cobra.Command{
	Use:   "identity",
	Short: "Manage polecat identities",
	Long: `Manage polecat identities and their work history (CV).

Each polecat has a persistent identity tracked via agent beads.
The identity includes work history, session count, and performance metrics.`,
	RunE: requireSubcommand,
}

var polecatIdentityShowCmd = &cobra.Command{
	Use:   "show <rig> <polecat>",
	Short: "Show polecat identity with CV summary",
	Long: `Show detailed identity information for a polecat including work history.

Displays:
  - Identity bead ID and creation date
  - Session count
  - Completion statistics (issues completed, failed, abandoned)
  - Language breakdown from file extensions
  - Work type breakdown (feat, fix, refactor, etc.)
  - Recent work list with relative timestamps

Examples:
  gt polecat identity show gastown jasper
  gt polecat identity show gastown jasper --json`,
	Args: cobra.ExactArgs(2),
	RunE: runPolecatIdentityShow,
}

func init() {
	polecatIdentityShowCmd.Flags().BoolVar(&polecatIdentityJSON, "json", false, "Output as JSON")

	polecatIdentityCmd.AddCommand(polecatIdentityShowCmd)
	polecatCmd.AddCommand(polecatIdentityCmd)
}

// CVSummary represents the CV/work history summary for a polecat.
type CVSummary struct {
	Identity         string            `json:"identity"`
	Created          string            `json:"created,omitempty"`
	Sessions         int               `json:"sessions"`
	IssuesCompleted  int               `json:"issues_completed"`
	IssuesFailed     int               `json:"issues_failed"`
	IssuesAbandoned  int               `json:"issues_abandoned"`
	Languages        map[string]int    `json:"languages,omitempty"`
	WorkTypes        map[string]int    `json:"work_types,omitempty"`
	AvgCompletionMin int               `json:"avg_completion_minutes,omitempty"`
	FirstPassRate    float64           `json:"first_pass_rate,omitempty"`
	RecentWork       []RecentWorkItem  `json:"recent_work,omitempty"`
}

// RecentWorkItem represents a recent work item in the CV.
type RecentWorkItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Type      string `json:"type,omitempty"`
	Completed string `json:"completed"`
	Ago       string `json:"ago"`
}

func runPolecatIdentityShow(cmd *cobra.Command, args []string) error {
	rigName := args[0]
	polecatName := args[1]

	mgr, r, err := getPolecatManager(rigName)
	if err != nil {
		return err
	}

	// Verify polecat exists
	p, err := mgr.Get(polecatName)
	if err != nil {
		return fmt.Errorf("polecat '%s' not found in rig '%s'", polecatName, rigName)
	}

	// Build identity bead ID
	identityBeadID := beads.PolecatBeadID(rigName, polecatName)

	// Get CV summary
	cv, err := buildCVSummary(r.Path, rigName, polecatName, identityBeadID, p.ClonePath)
	if err != nil {
		return fmt.Errorf("building CV summary: %w", err)
	}

	// JSON output
	if polecatIdentityJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(cv)
	}

	// Human-readable output
	fmt.Printf("\n%s %s\n", style.Bold.Render("Identity:"), cv.Identity)
	if cv.Created != "" {
		fmt.Printf("%s  %s\n", style.Bold.Render("Created:"), cv.Created)
	}
	fmt.Printf("%s %d\n", style.Bold.Render("Sessions:"), cv.Sessions)

	// CV Summary section
	fmt.Printf("\n%s\n", style.Bold.Render("CV Summary:"))
	fmt.Printf("  Issues completed: %s\n", style.Success.Render(fmt.Sprintf("%d", cv.IssuesCompleted)))
	fmt.Printf("  Issues failed:    %s\n", formatCountStyled(cv.IssuesFailed, style.Error))
	fmt.Printf("  Issues abandoned: %s\n", formatCountStyled(cv.IssuesAbandoned, style.Warning))

	// Language stats
	if len(cv.Languages) > 0 {
		fmt.Printf("\n  %s %s\n", style.Bold.Render("Languages:"), formatLanguageStats(cv.Languages))
	}

	// Work type stats
	if len(cv.WorkTypes) > 0 {
		fmt.Printf("  %s     %s\n", style.Bold.Render("Types:"), formatWorkTypeStats(cv.WorkTypes))
	}

	// Performance metrics
	if cv.AvgCompletionMin > 0 {
		fmt.Printf("\n  Avg completion time: %d minutes\n", cv.AvgCompletionMin)
	}
	if cv.FirstPassRate > 0 {
		fmt.Printf("  First-pass success:  %.0f%%\n", cv.FirstPassRate*100)
	}

	// Recent work
	if len(cv.RecentWork) > 0 {
		fmt.Printf("\n%s\n", style.Bold.Render("Recent work:"))
		for _, work := range cv.RecentWork {
			typeStr := ""
			if work.Type != "" {
				typeStr = work.Type + ": "
			}
			title := work.Title
			if len(title) > 40 {
				title = title[:37] + "..."
			}
			fmt.Printf("  %-10s %s%s  %s\n", work.ID, typeStr, title, style.Dim.Render(work.Ago))
		}
	}

	fmt.Println()
	return nil
}

// buildCVSummary constructs the CV summary for a polecat.
func buildCVSummary(rigPath, rigName, polecatName, identityBeadID, clonePath string) (*CVSummary, error) {
	cv := &CVSummary{
		Identity:   identityBeadID,
		Languages:  make(map[string]int),
		WorkTypes:  make(map[string]int),
		RecentWork: []RecentWorkItem{},
	}

	// Use clonePath for beads queries (has proper redirect setup)
	// Fall back to rigPath if clonePath is empty
	beadsQueryPath := clonePath
	if beadsQueryPath == "" {
		beadsQueryPath = rigPath
	}

	// Get agent bead info for creation date
	bd := beads.New(beadsQueryPath)
	agentBead, _, err := bd.GetAgentBead(identityBeadID)
	if err == nil && agentBead != nil {
		if agentBead.CreatedAt != "" && len(agentBead.CreatedAt) >= 10 {
			cv.Created = agentBead.CreatedAt[:10] // Just the date part
		}
	}

	// Count sessions from checkpoint files (session history)
	cv.Sessions = countPolecatSessions(rigPath, polecatName)

	// Query completed issues assigned to this polecat
	assignee := fmt.Sprintf("%s/polecats/%s", rigName, polecatName)
	completedIssues, err := queryAssignedIssues(beadsQueryPath, assignee, "closed")
	if err == nil {
		cv.IssuesCompleted = len(completedIssues)

		// Extract work types from issue titles/types
		for _, issue := range completedIssues {
			workType := extractWorkType(issue.Title, issue.Type)
			if workType != "" {
				cv.WorkTypes[workType]++
			}

			// Add to recent work (limit to 5)
			if len(cv.RecentWork) < 5 {
				ago := formatRelativeTime(issue.Updated)
				cv.RecentWork = append(cv.RecentWork, RecentWorkItem{
					ID:        issue.ID,
					Title:     issue.Title,
					Type:      workType,
					Completed: issue.Updated,
					Ago:       ago,
				})
			}
		}
	}

	// Query failed/escalated issues
	escalatedIssues, err := queryAssignedIssues(beadsQueryPath, assignee, "escalated")
	if err == nil {
		cv.IssuesFailed = len(escalatedIssues)
	}

	// Query abandoned issues (deferred)
	deferredIssues, err := queryAssignedIssues(beadsQueryPath, assignee, "deferred")
	if err == nil {
		cv.IssuesAbandoned = len(deferredIssues)
	}

	// Get language stats from git commits
	if clonePath != "" {
		langStats := getLanguageStats(clonePath)
		if len(langStats) > 0 {
			cv.Languages = langStats
		}
	}

	// Calculate first-pass success rate
	total := cv.IssuesCompleted + cv.IssuesFailed + cv.IssuesAbandoned
	if total > 0 {
		cv.FirstPassRate = float64(cv.IssuesCompleted) / float64(total)
	}

	return cv, nil
}

// IssueInfo holds basic issue information for CV queries.
type IssueInfo struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Type    string `json:"issue_type"`
	Status  string `json:"status"`
	Updated string `json:"updated_at"`
}

// queryAssignedIssues queries beads for issues assigned to a specific agent.
func queryAssignedIssues(rigPath, assignee, status string) ([]IssueInfo, error) {
	// Use bd list with filters
	args := []string{"list", "--assignee=" + assignee, "--json"}
	if status != "" {
		args = append(args, "--status="+status)
	}

	cmd := exec.Command("bd", args...)
	cmd.Dir = rigPath
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	if len(out) == 0 {
		return []IssueInfo{}, nil
	}

	var issues []IssueInfo
	if err := json.Unmarshal(out, &issues); err != nil {
		return nil, err
	}

	// Sort by updated date (most recent first)
	sort.Slice(issues, func(i, j int) bool {
		return issues[i].Updated > issues[j].Updated
	})

	return issues, nil
}

// extractWorkType extracts the work type from issue title or type.
func extractWorkType(title, issueType string) string {
	// Check explicit issue type first
	switch issueType {
	case "bug":
		return "fix"
	case "task", "feature":
		return "feat"
	case "epic":
		return "epic"
	}

	// Try to extract from conventional commit-style title
	title = strings.ToLower(title)
	prefixes := []string{"feat:", "fix:", "refactor:", "docs:", "test:", "chore:", "style:", "perf:"}
	for _, prefix := range prefixes {
		if strings.HasPrefix(title, prefix) {
			return strings.TrimSuffix(prefix, ":")
		}
	}

	// Try to infer from keywords
	if strings.Contains(title, "fix") || strings.Contains(title, "bug") {
		return "fix"
	}
	if strings.Contains(title, "add") || strings.Contains(title, "implement") || strings.Contains(title, "create") {
		return "feat"
	}
	if strings.Contains(title, "refactor") || strings.Contains(title, "cleanup") {
		return "refactor"
	}

	return ""
}

// getLanguageStats analyzes git history to determine language distribution.
func getLanguageStats(clonePath string) map[string]int {
	stats := make(map[string]int)

	// Get list of files changed in commits by this author
	// We use git log with --name-only to get file names
	cmd := exec.Command("git", "log", "--name-only", "--pretty=format:", "--diff-filter=ACMR", "-100")
	cmd.Dir = clonePath
	out, err := cmd.Output()
	if err != nil {
		return stats
	}

	// Count file extensions
	extCount := make(map[string]int)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		ext := filepath.Ext(line)
		if ext != "" {
			extCount[ext]++
		}
	}

	// Map extensions to languages
	extToLang := map[string]string{
		".go":    "Go",
		".ts":    "TypeScript",
		".tsx":   "TypeScript",
		".js":    "JavaScript",
		".jsx":   "JavaScript",
		".py":    "Python",
		".rs":    "Rust",
		".java":  "Java",
		".rb":    "Ruby",
		".c":     "C",
		".cpp":   "C++",
		".h":     "C",
		".hpp":   "C++",
		".cs":    "C#",
		".swift": "Swift",
		".kt":    "Kotlin",
		".scala": "Scala",
		".php":   "PHP",
		".sh":    "Shell",
		".bash":  "Shell",
		".zsh":   "Shell",
		".md":    "Markdown",
		".yaml":  "YAML",
		".yml":   "YAML",
		".json":  "JSON",
		".toml":  "TOML",
		".sql":   "SQL",
		".html":  "HTML",
		".css":   "CSS",
		".scss":  "SCSS",
	}

	for ext, count := range extCount {
		if lang, ok := extToLang[ext]; ok {
			stats[lang] += count
		}
	}

	return stats
}

// formatRelativeTime returns a human-readable relative time string.
func formatRelativeTime(timestamp string) string {
	// Try RFC3339 format with timezone (ISO 8601)
	t, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		// Try RFC3339Nano
		t, err = time.Parse(time.RFC3339Nano, timestamp)
		if err != nil {
			// Try without timezone
			t, err = time.Parse("2006-01-02T15:04:05", timestamp)
			if err != nil {
				// Try alternative format
				t, err = time.Parse("2006-01-02 15:04:05", timestamp)
				if err != nil {
					// Try date only
					t, err = time.Parse("2006-01-02", timestamp)
					if err != nil {
						return ""
					}
				}
			}
		}
	}

	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		mins := int(d.Minutes())
		if mins == 1 {
			return "1m ago"
		}
		return fmt.Sprintf("%dm ago", mins)
	case d < 24*time.Hour:
		hours := int(d.Hours())
		if hours == 1 {
			return "1h ago"
		}
		return fmt.Sprintf("%dh ago", hours)
	case d < 7*24*time.Hour:
		days := int(d.Hours() / 24)
		if days == 1 {
			return "1d ago"
		}
		return fmt.Sprintf("%dd ago", days)
	default:
		weeks := int(d.Hours() / 24 / 7)
		if weeks == 1 {
			return "1w ago"
		}
		return fmt.Sprintf("%dw ago", weeks)
	}
}

// formatCountStyled formats a count with appropriate styling using lipgloss.Style.
func formatCountStyled(count int, s lipgloss.Style) string {
	if count == 0 {
		return style.Dim.Render("0")
	}
	return s.Render(strconv.Itoa(count))
}

// countPolecatSessions counts the number of sessions from checkpoint files.
func countPolecatSessions(rigPath, polecatName string) int {
	// Look for checkpoint files in the polecat's directory
	checkpointDir := filepath.Join(rigPath, "polecats", polecatName, ".checkpoints")
	entries, err := os.ReadDir(checkpointDir)
	if err != nil {
		// Also check at rig level
		checkpointDir = filepath.Join(rigPath, ".checkpoints")
		entries, err = os.ReadDir(checkpointDir)
		if err != nil {
			return 0
		}
	}

	// Count checkpoint files that contain this polecat's name
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() && strings.Contains(entry.Name(), polecatName) {
			count++
		}
	}

	// If no checkpoint files found, return at least 1 if polecat exists
	if count == 0 {
		return 1
	}
	return count
}

// formatLanguageStats formats language statistics for display.
func formatLanguageStats(langs map[string]int) string {
	// Sort by count descending
	type langCount struct {
		lang  string
		count int
	}
	var sorted []langCount
	for lang, count := range langs {
		sorted = append(sorted, langCount{lang, count})
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].count > sorted[j].count
	})

	// Format top languages
	var parts []string
	for i, lc := range sorted {
		if i >= 3 { // Show top 3
			break
		}
		parts = append(parts, fmt.Sprintf("%s (%d)", lc.lang, lc.count))
	}
	return strings.Join(parts, ", ")
}

// formatWorkTypeStats formats work type statistics for display.
func formatWorkTypeStats(types map[string]int) string {
	// Sort by count descending
	type typeCount struct {
		typ   string
		count int
	}
	var sorted []typeCount
	for typ, count := range types {
		sorted = append(sorted, typeCount{typ, count})
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].count > sorted[j].count
	})

	// Format all types
	var parts []string
	for _, tc := range sorted {
		parts = append(parts, fmt.Sprintf("%s (%d)", tc.typ, tc.count))
	}
	return strings.Join(parts, ", ")
}
