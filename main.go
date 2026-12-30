// sync-all keeps a projects folder in sync with your GitHub account:
// it clones the repos you are missing, fast-forward pulls the ones you
// have, pushes your confirmed commits, and shows per-repo details
// (changed files, commit, history, branches) — only after you confirm
// a plan, and never by merging, rebasing, forcing or overwriting
// local work.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/erffanhub-00/sync-all/internal/core"
	"github.com/erffanhub-00/sync-all/internal/gitx"
	"github.com/erffanhub-00/sync-all/internal/tui"
)

const version = "1.1.1"

func main() {
	folder := flag.String("folder", "", "your projects folder (remembered for next runs)")
	reportOnly := flag.Bool("report", false, "only scan and print the report, then exit; changes nothing")
	showVersion := flag.Bool("version", false, "print the sync-all version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("sync-all", version)
		return
	}

	release, err := core.Lock()
	if err != nil {
		fmt.Fprintln(os.Stderr, "sync-all:", err)
		os.Exit(1)
	}
	defer release()

	cfg, err := core.LoadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "sync-all:", err)
		os.Exit(1)
	}
	if *folder != "" {
		if err := core.ValidateWorkspace(*folder); err != nil {
			fmt.Fprintln(os.Stderr, "sync-all:", err)
			os.Exit(1)
		}
		cfg.Workspace = *folder
		cfg.Save()
	}

	scanner := core.NewScanner()
	scanner.GitHubSource = core.ProductionGitHubSource(gitx.New())
	engine := &core.Engine{Git: gitx.New()}

	if *reportOnly {
		rep, err := scanner.Scan(context.Background(), cfg.Workspace)
		if err != nil {
			fmt.Fprintln(os.Stderr, "sync-all:", err)
			os.Exit(1)
		}
		fmt.Print(core.RenderReport(rep))
		return
	}

	program := tea.NewProgram(tui.New(cfg, scanner, engine), tea.WithAltScreen(), tea.WithMouseCellMotion())
	if _, err := program.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "sync-all:", err)
		os.Exit(1)
	}
}
