package config

import (
	"adroit/log"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	StateFileName     = "state.json"
	InstancesFileName = "instances.json"
)

// InstanceStorage handles instance-related operations
type InstanceStorage interface {
	// SaveInstances saves the raw instance data
	SaveInstances(instancesJSON json.RawMessage) error
	// GetInstances returns the raw instance data
	GetInstances() json.RawMessage
	// DeleteAllInstances removes all stored instances
	DeleteAllInstances() error
}

// AppState handles application-level state
type AppState interface {
	// GetHelpScreensSeen returns the bitmask of seen help screens
	GetHelpScreensSeen() uint32
	// SetHelpScreensSeen updates the bitmask of seen help screens
	SetHelpScreensSeen(seen uint32) error
	// GetDevStackInstance returns the title of the session the dev stack was
	// last pointed at
	GetDevStackInstance() string
	// SetDevStackInstance records the session the dev stack is pointed at
	SetDevStackInstance(title string) error
	// GetKilledSessions returns the killed sessions that can still be restored,
	// most recently killed first
	GetKilledSessions() []KilledSession
	// AddKilledSession records a session that was just killed
	AddKilledSession(killed KilledSession) error
}

// maxKilledSessions bounds the restore list. It is a record of accidents and
// second thoughts, not an archive: past a few dozen the picker is longer than
// the screen and the conversations at the bottom are older than the code they
// were about.
const maxKilledSessions = 50

// KilledSession is what is left of a session after it is killed: enough to start
// a new one whose conversation carries on where the old one stopped.
//
// Deliberately not the session itself. The worktree and the branch are gone by
// the time this is written -- that is what killing means -- and the only thing
// that survives is the Claude transcript, which lives outside the repository
// entirely. See session/resume.
type KilledSession struct {
	// Title is what the session was called, which a restore offers back as the
	// new session's name.
	Title string `json:"title"`
	// Branch is the branch it was on, shown so a row can be told apart from
	// another restore of the same ticket.
	Branch string `json:"branch,omitempty"`
	// RepoPath is the repository the session belonged to; the restored session
	// starts from the same one.
	RepoPath string `json:"repo_path"`
	// Program is the command the session ran, so a restored session runs the
	// same agent with the same flags.
	Program string `json:"program"`
	// SessionID is the Claude conversation id, which `claude --resume` takes.
	SessionID string `json:"session_id,omitempty"`
	// TranscriptPath is the conversation on disk, copied into the restored
	// session's own project directory when it starts.
	TranscriptPath string `json:"transcript_path,omitempty"`
	// Summary is the first thing the user said in that conversation, which is
	// what makes one row tell itself apart from another.
	Summary string `json:"summary,omitempty"`
	// KilledAt is when it was killed, rendered as an age in the picker.
	KilledAt time.Time `json:"killed_at"`
}

// StateManager combines instance storage and app state management
type StateManager interface {
	InstanceStorage
	AppState
}

// State represents the application state that persists between sessions
type State struct {
	// HelpScreensSeen is a bitmask tracking which help screens have been shown
	HelpScreensSeen uint32 `json:"help_screens_seen"`
	// Instances stores the serialized instance data as raw JSON
	InstancesData json.RawMessage `json:"instances"`
	// DevStackInstance is the session title the development stack was last
	// pointed at. The stack runs in a tmux session that outlives this process,
	// so without a record of WHICH session it belongs to, a restarted Adroit
	// finds a stack holding the ports and no way to say whose it is.
	DevStackInstance string `json:"dev_stack_instance,omitempty"`
	// KilledSessions are the sessions that have been killed and can still be
	// restored, most recently killed first.
	KilledSessions []KilledSession `json:"killed_sessions,omitempty"`
}

// DefaultState returns the default state
func DefaultState() *State {
	return &State{
		HelpScreensSeen: 0,
		InstancesData:   json.RawMessage("[]"),
	}
}

// LoadState loads the state from disk. If it cannot be done, we return the default state.
func LoadState() *State {
	configDir, err := GetConfigDir()
	if err != nil {
		log.ErrorLog.Printf("failed to get config directory: %v", err)
		return DefaultState()
	}

	statePath := filepath.Join(configDir, StateFileName)
	data, err := os.ReadFile(statePath)
	if err != nil {
		if os.IsNotExist(err) {
			// Create and save default state if file doesn't exist
			defaultState := DefaultState()
			if saveErr := SaveState(defaultState); saveErr != nil {
				log.WarningLog.Printf("failed to save default state: %v", saveErr)
			}
			return defaultState
		}

		log.WarningLog.Printf("failed to get state file: %v", err)
		return DefaultState()
	}

	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		log.ErrorLog.Printf("failed to parse state file: %v", err)
		return DefaultState()
	}

	return &state
}

// SaveState saves the state to disk
func SaveState(state *State) error {
	configDir, err := GetConfigDir()
	if err != nil {
		return fmt.Errorf("failed to get config directory: %w", err)
	}

	if err := os.MkdirAll(configDir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	statePath := filepath.Join(configDir, StateFileName)
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal state: %w", err)
	}

	return os.WriteFile(statePath, data, 0644)
}

// InstanceStorage interface implementation

// SaveInstances saves the raw instance data
func (s *State) SaveInstances(instancesJSON json.RawMessage) error {
	s.InstancesData = instancesJSON
	return SaveState(s)
}

// GetInstances returns the raw instance data
func (s *State) GetInstances() json.RawMessage {
	return s.InstancesData
}

// DeleteAllInstances removes all stored instances
func (s *State) DeleteAllInstances() error {
	s.InstancesData = json.RawMessage("[]")
	return SaveState(s)
}

// AppState interface implementation

// GetHelpScreensSeen returns the bitmask of seen help screens
func (s *State) GetHelpScreensSeen() uint32 {
	return s.HelpScreensSeen
}

// SetHelpScreensSeen updates the bitmask of seen help screens
func (s *State) SetHelpScreensSeen(seen uint32) error {
	s.HelpScreensSeen = seen
	return SaveState(s)
}

// GetDevStackInstance returns the session title the dev stack is pointed at.
func (s *State) GetDevStackInstance() string {
	return s.DevStackInstance
}

// SetDevStackInstance records the session the dev stack is pointed at. An empty
// title means no stack is running.
func (s *State) SetDevStackInstance(title string) error {
	s.DevStackInstance = title
	return SaveState(s)
}

// GetKilledSessions returns the restorable sessions, most recently killed first.
func (s *State) GetKilledSessions() []KilledSession {
	return s.KilledSessions
}

// AddKilledSession records a session that was just killed, at the front of the
// list.
//
// A conversation appears once however many times it is killed and restored: the
// id is the identity, and a second record of the same one would offer the user
// the same conversation twice with only the age to tell them apart.
func (s *State) AddKilledSession(killed KilledSession) error {
	kept := make([]KilledSession, 0, len(s.KilledSessions)+1)
	kept = append(kept, killed)
	for _, existing := range s.KilledSessions {
		if killed.SessionID != "" && existing.SessionID == killed.SessionID {
			continue
		}
		kept = append(kept, existing)
	}
	if len(kept) > maxKilledSessions {
		kept = kept[:maxKilledSessions]
	}
	s.KilledSessions = kept
	return SaveState(s)
}
