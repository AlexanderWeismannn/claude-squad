package config

import (
	"adroit/log"
	"adroit/theme"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	ConfigFileName = "config.json"
	defaultProgram = "claude"
)

// GetConfigDir returns the path to the application's configuration directory
func GetConfigDir() (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("failed to get config home directory: %w", err)
	}
	return filepath.Join(homeDir, ".adroit"), nil
}

// Profile represents a named program configuration
type Profile struct {
	Name    string `json:"name"`
	Program string `json:"program"`
}

// Config represents the application configuration
type Config struct {
	// DefaultProgram is the default program to run in new instances
	DefaultProgram string `json:"default_program"`
	// AutoYes is a flag to automatically accept all prompts.
	AutoYes bool `json:"auto_yes"`
	// DaemonPollInterval is the interval (ms) at which the daemon polls sessions for autoyes mode.
	DaemonPollInterval int `json:"daemon_poll_interval"`
	// BranchPrefix is the prefix used for git branches created by the application.
	BranchPrefix string `json:"branch_prefix"`
	// Profiles is a list of named program profiles.
	Profiles []Profile `json:"profiles,omitempty"`
	// Theme names a built-in colour palette. Empty or "default" keeps the one the
	// interface ships with; an unknown name warns and falls back to it, because a
	// typo in a decoration is no reason to refuse to start.
	Theme string `json:"theme,omitempty"`
	// Colors overrides individual roles on top of Theme. A value is either a bare
	// colour used for both terminal backgrounds, or {"light": …, "dark": …}.
	Colors map[string]theme.Pair `json:"colors,omitempty"`
	// PreserveBranchCase keeps the case of a new session's branch name instead of
	// lower-casing it. Off by default: two sessions differing only in case would
	// produce two branches a case-insensitive filesystem cannot hold at once, since
	// git stores refs as files.
	PreserveBranchCase bool `json:"preserve_branch_case,omitempty"`
	// GitHubCIStatus controls the CI status badge shown next to each branch in
	// the instance list. Nil means enabled: the badge is opt-out, and every config
	// written before the feature existed has no such key, so nil must not read as
	// false or the feature would be invisible on upgrade.
	GitHubCIStatus *bool `json:"github_ci_status,omitempty"`
	// UpstreamStatus controls the badge saying a session's branch is behind or
	// diverged from its remote counterpart, and the key that updates it. Nil
	// means enabled, for the same upgrade reason as GitHubCIStatus. Switch it off
	// on a metered or offline connection: it is the one feature here that fetches
	// from the network on a timer.
	UpstreamStatus *bool `json:"upstream_status,omitempty"`
	// SyncBaseBranch fast-forwards the repository's default branch to its
	// upstream before a new session branches off it, so a session started on a
	// stale master does not begin its life behind. Nil means enabled, for the
	// same upgrade reason as GitHubCIStatus. Switch it off on a metered or
	// offline connection, or where the default branch is deliberately held back.
	SyncBaseBranch *bool `json:"sync_base_branch,omitempty"`
	// Dev describes the development stack a session can run. Nil disables the
	// feature: there is no sensible default command for an arbitrary repository,
	// and guessing one would run something unexpected in the worktree.
	Dev *DevConfig `json:"dev,omitempty"`
}

// DevConfig describes a long-running development stack -- servers, watchers, a
// queue worker -- that one session at a time can own.
//
// The stack is a SINGLETON pointed at a session, not one stack per session: the
// ports it binds and the services it talks to are machine-wide, so two sessions
// running it at once would collide on the first listen. Pointing it somewhere
// else tears the old one down.
type DevConfig struct {
	// Command is the shell command that runs the whole stack, from the worktree
	// root. One command, not a list: the pane it runs in is captured whole for
	// display, and tmux capture-pane reads a single pane, so a stack split across
	// panes would show only a fraction of itself. Multiplex inside the command.
	Command string `json:"command"`
	// Env is added to the inherited environment for Command.
	Env map[string]string `json:"env,omitempty"`
	// Checks are the readiness lamps, polled together until all pass.
	Checks []DevCheck `json:"checks,omitempty"`
	// OpenURL is opened once every check passes. Empty opens nothing.
	OpenURL string `json:"open_url,omitempty"`
	// OpenCommand opens OpenURL, which is appended as the final argument. Empty
	// picks a platform default.
	OpenCommand []string `json:"open_command,omitempty"`
	// ReadyTimeoutSeconds bounds the wait for the checks. Zero means 180.
	ReadyTimeoutSeconds int `json:"ready_timeout_seconds,omitempty"`
}

// DevCheck is one readiness lamp.
type DevCheck struct {
	// Name labels the lamp.
	Name string `json:"name"`
	// Type is "tcp" or "http".
	Type string `json:"type"`
	// Target is host:port for tcp, a URL for http.
	Target string `json:"target"`
	// ExpectStatus, for http, is the status code that counts as healthy. Zero
	// accepts any response at all, which is the right bar for "is it listening":
	// a 401 or a 404 proves a server is answering as well as a 200 does.
	ExpectStatus int `json:"expect_status,omitempty"`
	// OwnCwd requires the process holding the port to be running inside the
	// session's worktree. Without it a server left over from ANOTHER worktree
	// answers on the same port and every lamp goes green while the code being
	// served is the wrong branch -- the exact confusion switching exists to end.
	// Only meaningful for a port this stack owns; never for a shared service.
	OwnCwd bool `json:"own_cwd,omitempty"`
	// StartCommand is run once, before polling, when the check is already failing
	// as the stack starts. For a shared service the stack needs but does not own,
	// such as a system Redis.
	StartCommand string `json:"start_command,omitempty"`
}

// DefaultReadyTimeout is how long the stack has to bring every check up.
const DefaultReadyTimeout = 180

// ReadyTimeoutSecs resolves the configured timeout, applying the default.
func (d *DevConfig) ReadyTimeoutSecs() int {
	if d == nil || d.ReadyTimeoutSeconds <= 0 {
		return DefaultReadyTimeout
	}
	return d.ReadyTimeoutSeconds
}

// CIStatusEnabled reports whether the GitHub CI status badge should be shown.
func (c *Config) CIStatusEnabled() bool {
	return c.GitHubCIStatus == nil || *c.GitHubCIStatus
}

// UpstreamStatusEnabled reports whether a session's standing against its remote
// branch should be tracked and shown.
func (c *Config) UpstreamStatusEnabled() bool {
	return c.UpstreamStatus == nil || *c.UpstreamStatus
}

// SyncBaseBranchEnabled reports whether the default branch should be brought up
// to date before a new session's branch is cut from it.
func (c *Config) SyncBaseBranchEnabled() bool {
	return c.SyncBaseBranch == nil || *c.SyncBaseBranch
}

// GetProgram returns the program to run. If Profiles is non-empty and
// DefaultProgram matches a profile name, that profile's Program is returned.
// Otherwise DefaultProgram is returned as-is.
func (c *Config) GetProgram() string {
	for _, p := range c.Profiles {
		if p.Name == c.DefaultProgram {
			return p.Program
		}
	}
	return c.DefaultProgram
}

// GetProfiles returns a unified list of profiles. If Profiles is defined,
// those are returned with the default profile first. Otherwise, a single
// profile is synthesized from DefaultProgram.
func (c *Config) GetProfiles() []Profile {
	if len(c.Profiles) == 0 {
		return []Profile{{Name: c.DefaultProgram, Program: c.DefaultProgram}}
	}
	// Reorder so the default profile comes first.
	profiles := make([]Profile, 0, len(c.Profiles))
	for _, p := range c.Profiles {
		if p.Name == c.DefaultProgram {
			profiles = append(profiles, p)
			break
		}
	}
	for _, p := range c.Profiles {
		if p.Name != c.DefaultProgram {
			profiles = append(profiles, p)
		}
	}
	return profiles
}

// DefaultConfig returns the default configuration
func DefaultConfig() *Config {
	program, err := GetClaudeCommand()
	if err != nil {
		log.ErrorLog.Printf("failed to get claude command: %v", err)
		program = defaultProgram
	}

	return &Config{
		DefaultProgram:     program,
		AutoYes:            false,
		DaemonPollInterval: 1000,
		GitHubCIStatus:     boolPtr(true),
		Theme:              "default",
		BranchPrefix: func() string {
			user, err := user.Current()
			if err != nil || user == nil || user.Username == "" {
				log.ErrorLog.Printf("failed to get current user: %v", err)
				return "session/"
			}
			return fmt.Sprintf("%s/", strings.ToLower(user.Username))
		}(),
	}
}

func boolPtr(b bool) *bool { return &b }

// GetClaudeCommand attempts to find the "claude" command in the user's shell
// It checks in the following order:
// 1. Shell alias resolution: using "which" command
// 2. PATH lookup
//
// If both fail, it returns an error.
func GetClaudeCommand() (string, error) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/bash" // Default to bash if SHELL is not set
	}

	// Force the shell to load the user's profile and then run the command
	// For zsh, source .zshrc; for bash, source .bashrc
	var shellCmd string
	if strings.Contains(shell, "zsh") {
		shellCmd = "source ~/.zshrc &>/dev/null || true; which claude"
	} else if strings.Contains(shell, "bash") {
		shellCmd = "source ~/.bashrc &>/dev/null || true; which claude"
	} else {
		shellCmd = "which claude"
	}

	cmd := exec.Command(shell, "-c", shellCmd)
	output, err := cmd.Output()
	if err == nil && len(output) > 0 {
		path := strings.TrimSpace(string(output))
		if path != "" {
			// Check if the output is an alias definition and extract the actual path
			// Handle formats like "claude: aliased to /path/to/claude" or other shell-specific formats
			aliasRegex := regexp.MustCompile(`(?:aliased to|->|=)\s*([^\s]+)`)
			matches := aliasRegex.FindStringSubmatch(path)
			if len(matches) > 1 {
				path = matches[1]
			}
			return path, nil
		}
	}

	// Otherwise, try to find in PATH directly
	claudePath, err := exec.LookPath("claude")
	if err == nil {
		return claudePath, nil
	}

	return "", fmt.Errorf("claude command not found in aliases or PATH")
}

func LoadConfig() *Config {
	configDir, err := GetConfigDir()
	if err != nil {
		log.ErrorLog.Printf("failed to get config directory: %v", err)
		return DefaultConfig()
	}

	configPath := filepath.Join(configDir, ConfigFileName)
	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Create and save default config if file doesn't exist
			defaultCfg := DefaultConfig()
			if saveErr := saveConfig(defaultCfg); saveErr != nil {
				log.WarningLog.Printf("failed to save default config: %v", saveErr)
			}
			return defaultCfg
		}

		log.WarningLog.Printf("failed to get config file: %v", err)
		return DefaultConfig()
	}

	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		log.ErrorLog.Printf("failed to parse config file: %v", err)
		return DefaultConfig()
	}

	return &config
}

// saveConfig saves the configuration to disk
func saveConfig(config *Config) error {
	configDir, err := GetConfigDir()
	if err != nil {
		return fmt.Errorf("failed to get config directory: %w", err)
	}

	if err := os.MkdirAll(configDir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	configPath := filepath.Join(configDir, ConfigFileName)
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	return os.WriteFile(configPath, data, 0644)
}

// SaveConfig exports the saveConfig function for use by other packages
func SaveConfig(config *Config) error {
	return saveConfig(config)
}
