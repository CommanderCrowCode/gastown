package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/steveyegge/gastown/internal/beads"
	"github.com/steveyegge/gastown/internal/style"
)

var polecatIdentityShowJSON bool

var polecatIdentityCmd = &cobra.Command{
	Use:   "identity",
	Short: "Manage polecat identities",
	Long: `Manage polecat identity information.

A polecat identity includes session history, work completion stats,
and language experience.`,
	RunE: requireSubcommand,
}

var polecatIdentityShowCmd = &cobra.Command{
	Use:   "show <rig> <polecat>",
	Short: "Show polecat identity with CV summary",
	Long: `Show polecat identity with curriculum vitae summary.

Displays comprehensive information about a polecat including:
  - Identity and creation date
  - Session count
  - Completion statistics (issues completed/failed/abandoned)
  - Language experience from file extensions
  - Recent work history

Examples:
  gt polecat identity show gastown jasper
  gt polecat identity show gastown jasper --json`,
	Args: cobra.ExactArgs(2),
	RunE: runPolecatIdentityShow,
}

// CVSummary represents the CV summary for JSON output.
type CVSummary struct {
	Identity      string            `json:"identity"`
	Rig           string            `json:"rig"`
	Name          string            `json:"name"`
	CreatedAt     string            `json:"created_at,omitempty"`
	SessionCount  int               `json:"session_count"`
	Stats         CVStats           `json:"stats"`
	Languages     map[string]int    `json:"languages"`
	Types         map[string]int    `json:"types"`
	AvgCompletion string            `json:"avg_completion_time,omitempty"`
	SuccessRate   float64           `json:"first_pass_success_rate"`
	RecentWork    []RecentWorkItem  `json:"recent_work"`
}

// CVStats represents completion statistics.
type CVStats struct {
	Completed int `json:"completed"`
	Failed    int `json:"failed"`
	Abandoned int `json:"abandoned"`
}

// RecentWorkItem represents a recent work item.
type RecentWorkItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	ClosedAt  string `json:"closed_at,omitempty"`
	RelTime   string `json:"relative_time"`
}

var polecatIdentityAddCmd = &cobra.Command{
	Use:   "add <rig> <name>",
	Short: "Add a new polecat to a rig",
	Long: `Add a new polecat to a rig.

Creates a polecat directory, clones the rig repo, creates a work branch,
and initializes state.

Example:
  gt polecat identity add greenplace Toast`,
	Args: cobra.ExactArgs(2),
	RunE: runPolecatIdentityAdd,
}

func init() {
	polecatIdentityShowCmd.Flags().BoolVar(&polecatIdentityShowJSON, "json", false, "Output as JSON")

	polecatIdentityCmd.AddCommand(polecatIdentityShowCmd)
	polecatIdentityCmd.AddCommand(polecatIdentityAddCmd)
	polecatCmd.AddCommand(polecatIdentityCmd)
}

// runPolecatIdentityAdd delegates to the existing polecat add implementation.
func runPolecatIdentityAdd(cmd *cobra.Command, args []string) error {
	rigName := args[0]
	polecatName := args[1]

	mgr, _, err := getPolecatManager(rigName)
	if err != nil {
		return err
	}

	fmt.Printf("Adding polecat %s to rig %s...\n", polecatName, rigName)

	p, err := mgr.Add(polecatName)
	if err != nil {
		return fmt.Errorf("adding polecat: %w", err)
	}

	fmt.Printf("%s Polecat %s added.\n", style.SuccessPrefix, p.Name)
	fmt.Printf("  %s\n", style.Dim.Render(p.ClonePath))
	fmt.Printf("  Branch: %s\n", style.Dim.Render(p.Branch))

	return nil
}

func runPolecatIdentityShow(cmd *cobra.Command, args []string) error {
	rigName := args[0]
	polecatName := args[1]

	// Get rig info
	_, r, err := getPolecatManager(rigName)
	if err != nil {
		return err
	}

	// Build polecat identity
	prefix := beads.GetPrefixForRig(filepath.Dir(r.Path), rigName)
	identity := beads.PolecatBeadIDWithPrefix(prefix, rigName, polecatName)
	address := fmt.Sprintf("%s/polecats/%s", rigName, polecatName)

	// Get agent bead info
	bd := beads.New(r.Path)
	agentIssue, _, err := bd.GetAgentBead(identity)

	var createdAt string
	if err == nil && agentIssue != nil {
		createdAt = agentIssue.CreatedAt
	}

	// Query completed issues
	completedIssues, err := bd.List(beads.ListOptions{
		Status:   "closed",
		Assignee: address,
		Priority: -1,
	})
	if err != nil {
		// Non-fatal, continue with empty list
		completedIssues = nil
	}

	// Calculate stats
	stats := CVStats{}
	types := make(map[string]int)
	var recentWork []RecentWorkItem

	for _, issue := range completedIssues {
		// Count by outcome - check for failure/abandoned labels
		if hasAnyLabel(issue, "abandoned", "canceled") {
			stats.Abandoned++
		} else if hasAnyLabel(issue, "failed", "stuck") {
			stats.Failed++
		} else {
			stats.Completed++
		}

		// Count by type
		issueType := extractIssueType(issue)
		if issueType != "" {
			types[issueType]++
		}

		// Add to recent work
		recentWork = append(recentWork, RecentWorkItem{
			ID:       issue.ID,
			Title:    truncateTitle(issue.Title, 50),
			Status:   issue.Status,
			ClosedAt: issue.ClosedAt,
		})
	}

	// Sort recent work by closed date (most recent first) and limit to 5
	sort.Slice(recentWork, func(i, j int) bool {
		return recentWork[i].ClosedAt > recentWork[j].ClosedAt
	})
	if len(recentWork) > 5 {
		recentWork = recentWork[:5]
	}

	// Add relative times
	for i := range recentWork {
		recentWork[i].RelTime = formatRelativeTime(recentWork[i].ClosedAt)
	}

	// Get language stats from git history
	languages := getLanguageStats(r.Path, polecatName)

	// Calculate session count from git log (count unique session IDs in commits)
	sessionCount := countSessions(r.Path, polecatName)

	// Calculate success rate
	var successRate float64
	total := stats.Completed + stats.Failed + stats.Abandoned
	if total > 0 {
		successRate = float64(stats.Completed) / float64(total) * 100
	}

	// Build summary
	summary := CVSummary{
		Identity:     identity,
		Rig:          rigName,
		Name:         polecatName,
		CreatedAt:    createdAt,
		SessionCount: sessionCount,
		Stats:        stats,
		Languages:    languages,
		Types:        types,
		SuccessRate:  successRate,
		RecentWork:   recentWork,
	}

	// JSON output
	if polecatIdentityShowJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(summary)
	}

	// Human-readable output
	fmt.Printf("Identity: %s\n", style.Bold.Render(identity))
	if createdAt != "" {
		fmt.Printf("Created:  %s\n", formatDate(createdAt))
	}
	fmt.Printf("Sessions: %d\n", sessionCount)
	fmt.Println()

	fmt.Println(style.Bold.Render("CV Summary:"))
	fmt.Printf("  Issues completed: %s\n", style.Success.Render(fmt.Sprintf("%d", stats.Completed)))
	fmt.Printf("  Issues failed:    %s\n", style.Error.Render(fmt.Sprintf("%d", stats.Failed)))
	fmt.Printf("  Issues abandoned: %s\n", style.Warning.Render(fmt.Sprintf("%d", stats.Abandoned)))
	fmt.Println()

	// Languages
	if len(languages) > 0 {
		fmt.Printf("  Languages: %s\n", formatLanguages(languages))
	}

	// Types
	if len(types) > 0 {
		fmt.Printf("  Types:     %s\n", formatTypes(types))
	}
	fmt.Println()

	// Success rate
	if total > 0 {
		fmt.Printf("  First-pass success: %s\n", style.Info.Render(fmt.Sprintf("%.0f%%", successRate)))
	}
	fmt.Println()

	// Recent work
	if len(recentWork) > 0 {
		fmt.Println(style.Bold.Render("Recent work:"))
		for _, item := range recentWork {
			fmt.Printf("  %s  %s  %s\n",
				style.Dim.Render(item.ID),
				item.Title,
				style.Dim.Render(item.RelTime))
		}
	} else {
		fmt.Printf("Recent work: %s\n", style.Dim.Render("(none)"))
	}

	return nil
}

// hasAnyLabel checks if an issue has any of the specified labels.
func hasAnyLabel(issue *beads.Issue, labels ...string) bool {
	for _, label := range issue.Labels {
		for _, target := range labels {
			if label == target || strings.HasSuffix(label, ":"+target) {
				return true
			}
		}
	}
	return false
}

// extractIssueType extracts the issue type from labels (feat, fix, refactor, etc).
func extractIssueType(issue *beads.Issue) string {
	// Check title prefix first (conventional commits style)
	title := strings.ToLower(issue.Title)
	for _, prefix := range []string{"feat:", "fix:", "refactor:", "docs:", "test:", "chore:"} {
		if strings.HasPrefix(title, prefix) {
			return strings.TrimSuffix(prefix, ":")
		}
	}

	// Check labels
	for _, label := range issue.Labels {
		switch {
		case strings.Contains(label, "feature") || label == "feat":
			return "feat"
		case strings.Contains(label, "bug") || label == "fix":
			return "fix"
		case strings.Contains(label, "refactor"):
			return "refactor"
		}
	}

	// Check type field
	switch issue.Type {
	case "feature":
		return "feat"
	case "bug":
		return "fix"
	default:
		if issue.Type != "" {
			return issue.Type
		}
	}

	return ""
}

// getLanguageStats extracts language stats from git commit history.
func getLanguageStats(rigPath, polecatName string) map[string]int {
	languages := make(map[string]int)

	// Get commits by this polecat's branch
	branchPattern := fmt.Sprintf("polecat/%s-*", polecatName)
	cmd := exec.Command("git", "log", "--name-only", "--pretty=format:", "--all",
		"--author=claude", "--grep="+polecatName, "--", ".")
	cmd.Dir = rigPath

	output, err := cmd.Output()
	if err != nil {
		// Try alternative: look at files changed in polecat branches
		cmd = exec.Command("git", "for-each-ref", "--format=%(refname:short)",
			"refs/heads/"+branchPattern)
		cmd.Dir = rigPath
		branchOutput, _ := cmd.Output()
		branches := strings.Split(strings.TrimSpace(string(branchOutput)), "\n")

		for _, branch := range branches {
			if branch == "" {
				continue
			}
			diffCmd := exec.Command("git", "diff", "--name-only", "main..."+branch)
			diffCmd.Dir = rigPath
			diffOutput, _ := diffCmd.Output()
			countFileExtensions(string(diffOutput), languages)
		}
		return languages
	}

	countFileExtensions(string(output), languages)
	return languages
}

// countFileExtensions counts file extensions from a newline-separated list of files.
func countFileExtensions(files string, languages map[string]int) {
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
		".cc":    "C++",
		".h":     "C",
		".hpp":   "C++",
		".sh":    "Shell",
		".bash":  "Shell",
		".yaml":  "YAML",
		".yml":   "YAML",
		".json":  "JSON",
		".toml":  "TOML",
		".md":    "Markdown",
		".sql":   "SQL",
		".html":  "HTML",
		".css":   "CSS",
		".scss":  "SCSS",
	}

	for _, file := range strings.Split(files, "\n") {
		file = strings.TrimSpace(file)
		if file == "" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(file))
		if lang, ok := extToLang[ext]; ok {
			languages[lang]++
		}
	}
}

// countSessions counts unique session IDs from git commits.
func countSessions(rigPath, polecatName string) int {
	// Count branches for this polecat as a proxy for sessions
	branchPattern := fmt.Sprintf("polecat/%s-*", polecatName)
	cmd := exec.Command("git", "for-each-ref", "--format=%(refname:short)",
		"refs/heads/"+branchPattern)
	cmd.Dir = rigPath

	output, err := cmd.Output()
	if err != nil {
		return 0
	}

	count := 0
	for _, line := range strings.Split(string(output), "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}

	// Minimum of 1 if polecat exists
	if count == 0 {
		count = 1
	}
	return count
}

// formatLanguages formats the language map for display.
func formatLanguages(languages map[string]int) string {
	if len(languages) == 0 {
		return style.Dim.Render("(none)")
	}

	// Sort by count descending
	type langCount struct {
		lang  string
		count int
	}
	var sorted []langCount
	for lang, count := range languages {
		sorted = append(sorted, langCount{lang, count})
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].count > sorted[j].count
	})

	// Format top languages
	var parts []string
	for i, lc := range sorted {
		if i >= 5 {
			break
		}
		parts = append(parts, fmt.Sprintf("%s (%d)", lc.lang, lc.count))
	}

	return strings.Join(parts, ", ")
}

// formatTypes formats the types map for display.
func formatTypes(types map[string]int) string {
	if len(types) == 0 {
		return style.Dim.Render("(none)")
	}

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

	// Format
	var parts []string
	for _, tc := range sorted {
		parts = append(parts, fmt.Sprintf("%s (%d)", tc.typ, tc.count))
	}

	return strings.Join(parts, ", ")
}

// formatRelativeTime formats a timestamp as relative time (e.g., "2h ago").
func formatRelativeTime(timestamp string) string {
	if timestamp == "" {
		return ""
	}

	// Parse ISO timestamp
	t, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		// Try other formats
		t, err = time.Parse("2006-01-02T15:04:05", timestamp)
		if err != nil {
			t, err = time.Parse("2006-01-02", timestamp)
			if err != nil {
				return timestamp
			}
		}
	}

	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return fmt.Sprintf("%dw ago", int(d.Hours()/(24*7)))
	}
}

// formatDate formats a timestamp as a date.
func formatDate(timestamp string) string {
	if timestamp == "" {
		return ""
	}

	t, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		t, err = time.Parse("2006-01-02T15:04:05", timestamp)
		if err != nil {
			return timestamp
		}
	}

	return t.Format("2006-01-02")
}

// truncateTitle truncates a title to the specified length.
func truncateTitle(title string, maxLen int) string {
	if len(title) <= maxLen {
		return title
	}
	return title[:maxLen-3] + "..."
}
