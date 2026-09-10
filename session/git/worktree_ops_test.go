package git

import (
	"adroit/log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	log.Initialize(false)
	defer log.Close()
	os.Exit(m.Run())
}

func TestSetupFromExistingBranch_RemovesOrphanedDirectory(t *testing.T) {
	tempHome := t.TempDir()
	originalHome := os.Getenv("HOME")
	if err := os.Setenv("HOME", tempHome); err != nil {
		t.Fatalf("set HOME: %v", err)
	}
	defer func() {
		_ = os.Setenv("HOME", originalHome)
	}()

	repoPath := filepath.Join(t.TempDir(), "repo")
	mustRunGit(t, "", "init", repoPath)
	mustRunGit(t, repoPath, "config", "user.name", "Test User")
	mustRunGit(t, repoPath, "config", "user.email", "test@example.com")

	readmePath := filepath.Join(repoPath, "README.md")
	if err := os.WriteFile(readmePath, []byte("hello\n"), 0644); err != nil {
		t.Fatalf("write README: %v", err)
	}

	mustRunGit(t, repoPath, "add", "README.md")
	mustRunGit(t, repoPath, "commit", "-m", "initial")
	mustRunGit(t, repoPath, "branch", "feature/test")

	worktreePath := filepath.Join(tempHome, ".adroit", "worktrees", "feature-test")
	if err := os.MkdirAll(worktreePath, 0755); err != nil {
		t.Fatalf("mkdir orphaned worktree: %v", err)
	}

	junkPath := filepath.Join(worktreePath, "orphan.txt")
	if err := os.WriteFile(junkPath, []byte("orphaned\n"), 0644); err != nil {
		t.Fatalf("write orphan marker: %v", err)
	}

	g := &GitWorktree{
		repoPath:         repoPath,
		worktreePath:     worktreePath,
		branchName:       "feature/test",
		isExistingBranch: true,
	}

	if err := g.Setup(); err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	if _, err := os.Stat(junkPath); !os.IsNotExist(err) {
		t.Fatalf("orphan marker still exists after Setup, err = %v", err)
	}

	if valid, err := g.IsValidWorktree(); err != nil {
		t.Fatalf("IsValidWorktree() error = %v", err)
	} else if !valid {
		t.Fatal("expected Setup() to recreate a valid worktree")
	}

	currentBranch := mustRunGit(t, worktreePath, "branch", "--show-current")
	if currentBranch != "feature/test\n" {
		t.Fatalf("current branch = %q, want %q", currentBranch, "feature/test\n")
	}
}

func TestSetupFromExistingBranch_RecordsBaseCommit(t *testing.T) {
	tempHome := t.TempDir()
	originalHome := os.Getenv("HOME")
	if err := os.Setenv("HOME", tempHome); err != nil {
		t.Fatalf("set HOME: %v", err)
	}
	defer func() {
		_ = os.Setenv("HOME", originalHome)
	}()

	repoPath := filepath.Join(t.TempDir(), "repo")
	mustRunGit(t, "", "init", repoPath)
	mustRunGit(t, repoPath, "config", "user.name", "Test User")
	mustRunGit(t, repoPath, "config", "user.email", "test@example.com")

	readmePath := filepath.Join(repoPath, "README.md")
	if err := os.WriteFile(readmePath, []byte("hello\n"), 0644); err != nil {
		t.Fatalf("write README: %v", err)
	}

	mustRunGit(t, repoPath, "add", "README.md")
	mustRunGit(t, repoPath, "commit", "-m", "initial")
	mustRunGit(t, repoPath, "branch", "feature/test")

	g := &GitWorktree{
		repoPath:         repoPath,
		worktreePath:     filepath.Join(tempHome, ".adroit", "worktrees", "feature-test"),
		branchName:       "feature/test",
		isExistingBranch: true,
	}

	if err := g.Setup(); err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	want := strings.TrimSpace(mustRunGit(t, repoPath, "rev-parse", "feature/test"))
	if got := g.GetBaseCommitSHA(); got != want {
		t.Fatalf("GetBaseCommitSHA() = %q, want %q", got, want)
	}
}

func mustRunGit(t *testing.T, dir string, args ...string) string {
	t.Helper()

	cmdArgs := args
	if dir != "" {
		cmdArgs = append([]string{"-C", dir}, args...)
	}

	cmd := exec.Command("git", cmdArgs...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
	return string(output)
}

// A worktree that outlives the state entry naming it — the config directory moved,
// the state file was reset — still holds the branch, and git refuses to add a second
// worktree for it. Setup must adopt the existing one rather than fail forever.
func TestSetupFromExistingBranch_AdoptsWorktreeHoldingBranchElsewhere(t *testing.T) {
	tempHome := t.TempDir()
	originalHome := os.Getenv("HOME")
	if err := os.Setenv("HOME", tempHome); err != nil {
		t.Fatalf("set HOME: %v", err)
	}
	defer func() {
		_ = os.Setenv("HOME", originalHome)
	}()

	repoPath := filepath.Join(t.TempDir(), "repo")
	mustRunGit(t, "", "init", repoPath)
	mustRunGit(t, repoPath, "config", "user.name", "Test User")
	mustRunGit(t, repoPath, "config", "user.email", "test@example.com")

	if err := os.WriteFile(filepath.Join(repoPath, "README.md"), []byte("hello\n"), 0644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	mustRunGit(t, repoPath, "add", "README.md")
	mustRunGit(t, repoPath, "commit", "-m", "initial")
	mustRunGit(t, repoPath, "branch", "feature/test")

	// The worktree the old config directory left behind, with uncommitted work in it.
	strandedPath := filepath.Join(tempHome, ".claude-squad", "worktrees", "feature-test")
	mustRunGit(t, repoPath, "worktree", "add", strandedPath, "feature/test")
	workPath := filepath.Join(strandedPath, "in-progress.txt")
	if err := os.WriteFile(workPath, []byte("uncommitted\n"), 0644); err != nil {
		t.Fatalf("write in-progress work: %v", err)
	}

	g := &GitWorktree{
		repoPath:         repoPath,
		worktreePath:     filepath.Join(tempHome, ".adroit", "worktrees", "feature-test"),
		branchName:       "feature/test",
		isExistingBranch: true,
	}

	if err := g.Setup(); err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	if got := g.GetWorktreePath(); got != strandedPath {
		t.Fatalf("GetWorktreePath() = %q, want the stranded worktree %q", got, strandedPath)
	}
	if _, err := os.Stat(workPath); err != nil {
		t.Fatalf("uncommitted work was destroyed: %v", err)
	}
	want := strings.TrimSpace(mustRunGit(t, repoPath, "rev-parse", "feature/test"))
	if got := g.GetBaseCommitSHA(); got != want {
		t.Fatalf("GetBaseCommitSHA() = %q, want %q", got, want)
	}
}

// A registration left over for a directory that is gone must not block the add.
func TestSetupFromExistingBranch_PrunesStaleRegistrationForMissingDirectory(t *testing.T) {
	tempHome := t.TempDir()
	originalHome := os.Getenv("HOME")
	if err := os.Setenv("HOME", tempHome); err != nil {
		t.Fatalf("set HOME: %v", err)
	}
	defer func() {
		_ = os.Setenv("HOME", originalHome)
	}()

	repoPath := filepath.Join(t.TempDir(), "repo")
	mustRunGit(t, "", "init", repoPath)
	mustRunGit(t, repoPath, "config", "user.name", "Test User")
	mustRunGit(t, repoPath, "config", "user.email", "test@example.com")

	if err := os.WriteFile(filepath.Join(repoPath, "README.md"), []byte("hello\n"), 0644); err != nil {
		t.Fatalf("write README: %v", err)
	}
	mustRunGit(t, repoPath, "add", "README.md")
	mustRunGit(t, repoPath, "commit", "-m", "initial")
	mustRunGit(t, repoPath, "branch", "feature/test")

	strandedPath := filepath.Join(tempHome, ".claude-squad", "worktrees", "feature-test")
	mustRunGit(t, repoPath, "worktree", "add", strandedPath, "feature/test")
	if err := os.RemoveAll(strandedPath); err != nil {
		t.Fatalf("remove stranded worktree directory: %v", err)
	}

	newPath := filepath.Join(tempHome, ".adroit", "worktrees", "feature-test")
	g := &GitWorktree{
		repoPath:         repoPath,
		worktreePath:     newPath,
		branchName:       "feature/test",
		isExistingBranch: true,
	}

	if err := g.Setup(); err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	if got := g.GetWorktreePath(); got != newPath {
		t.Fatalf("GetWorktreePath() = %q, want %q", got, newPath)
	}
	if valid, err := g.IsValidWorktree(); err != nil || !valid {
		t.Fatalf("IsValidWorktree() = %v, %v; want true, nil", valid, err)
	}
}

// Naming a session after the ticket is the obvious thing to do, and with a
// prefix configured that used to produce "TASK-TASK-5635-UI" -- a branch nobody
// meant, which then names the worktree directory and every push.
func TestApplyBranchPrefixDoesNotDoubleUp(t *testing.T) {
	cases := []struct {
		prefix, name, want string
	}{
		{"TASK-", "5766-Noerr-Dynamics", "TASK-5766-Noerr-Dynamics"},
		{"TASK-", "TASK-5635-UI", "TASK-5635-UI"},
		// A prefix typed either way means the same thing; the name keeps its own case.
		{"TASK-", "task-5635-ui", "task-5635-ui"},
		{"task-", "TASK-5635-UI", "TASK-5635-UI"},
		{"", "5635-UI", "5635-UI"},
		// Only a leading match counts: this is a name that merely mentions it.
		{"TASK-", "revert-TASK-5635", "TASK-revert-TASK-5635"},
	}
	for _, c := range cases {
		if got := applyBranchPrefix(c.prefix, c.name); got != c.want {
			t.Errorf("applyBranchPrefix(%q, %q) = %q, want %q", c.prefix, c.name, got, c.want)
		}
	}
}
