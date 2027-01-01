package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/jim-ww/kage/ui"
)

// State holds settings the app itself persists at runtime - dragged sidebar
// width, last opened chat, cycled sort order, ... - as opposed to Config,
// which holds settings a user (or a Nix module) sets deliberately. Kept in
// its own file (state.toml, next to config.toml) specifically so a
// declaratively-managed config.toml (e.g. written read-only by Nix/
// home-manager) is never clobbered by the app's own runtime writes: every
// Set* helper in setup.go that used to rewrite config.toml now rewrites
// state.toml instead, and Load never writes state.toml's fields back into
// config.toml.
type State struct {
	// SidebarWidth is persisted from dragging the sidebar border; 0 (unset)
	// means the width/4-based default.
	SidebarWidth int `toml:"sidebar_width,omitempty"`
	// InputHeight is persisted from dragging the compose box border; 0
	// (unset) means the DynamicHeight-based default.
	InputHeight int `toml:"input_height,omitempty"`
	// SidebarHidden is persisted from toggling the chat list (Ctrl+\ /
	// status-bar button); unset means open.
	SidebarHidden bool `toml:"sidebar_hidden,omitempty"`
	// FilePickerSortField is "created" or "updated"; persisted from
	// cycling sort in the attach-file picker; "updated" by default.
	FilePickerSortField string `toml:"file_picker_sort_field,omitempty"`
	// FilePickerSortAscending is persisted from cycling sort in the
	// attach-file picker; unset means descending.
	FilePickerSortAscending bool `toml:"file_picker_sort_ascending,omitempty"`
	// DefaultAccount is the JID set to open first on startup; unset means
	// LastAccount.
	DefaultAccount string `toml:"default_account,omitempty"`
	// LastAccount is the JID of the account last in use, opened on startup
	// without a DefaultAccount; unset means the first configured account.
	LastAccount string `toml:"last_account,omitempty"`
	// LastChats is, per account JID, the bare JID of the chat last opened in
	// it. The account opened on startup reopens its own, unless
	// Config.OpenLastChatDisabled.
	LastChats map[string]string `toml:"last_chats,omitempty"`
	// HiddenChats lists, per account JID, the bare JIDs of chats hidden
	// from the chat list. Hiding is local and reversible: the contact stays
	// in the roster, presence and messages keep arriving, and nothing is
	// removed from storage — see ui's hide action and the contact manager's
	// unhide. Persisted here rather than in config.toml because it's the
	// app recording a runtime choice, like the dragged sidebar width.
	HiddenChats map[string][]string `toml:"hidden_chats,omitempty"`
	// PinnedChats lists, per account JID, the bare JIDs of chats pinned to
	// the top of the chat list. Pinning only affects ordering — a pinned
	// chat sorts above every unpinned one regardless of activity (see
	// ui.sortChatsByActivity). Persisted here rather than in config.toml
	// for the same reason HiddenChats is.
	PinnedChats map[string][]string `toml:"pinned_chats,omitempty"`
	// MutedChats lists, per account JID, the bare JIDs of chats whose
	// incoming messages don't raise a desktop notification. They still
	// count as unread. Persisted here for the same reason HiddenChats is.
	MutedChats map[string][]string `toml:"muted_chats,omitempty"`
	// LocallyBlockedChats lists, per account JID, the bare JIDs of
	// contacts blocked by kage itself, on a server that can't block
	// (XEP-0191): what they send is dropped here, but still reaches the
	// account's other clients, and they still see our presence. Persisted
	// here for the same reason HiddenChats is.
	LocallyBlockedChats map[string][]string `toml:"locally_blocked_chats,omitempty"`
	// AccountStatuses is JID -> configured presence ("", "chat", "away",
	// "xa", "dnd", "offline"), persisted immediately whenever changed from
	// the UI so a restart comes back up in the same status. Keyed
	// separately from Config.Accounts (which is declarative/Nix-managed)
	// rather than living on the Account struct.
	AccountStatuses map[string]string `toml:"account_statuses,omitempty"`
	// ReactionEmojiUsage is emoji -> how many times the user has sent it as
	// a reaction (see ui.ReactionsSent). Ranked descending to build the
	// quick-pick default suggestions offered before any typing (see
	// ui.defaultEmojiSuggestions) so the picker converges on what this user
	// actually reaches for instead of a fixed list.
	ReactionEmojiUsage map[string]int `toml:"reaction_emoji_usage,omitempty"`
	// AudioInput/AudioOutput are the call microphone and speaker picked in
	// the call menu, by the audio backend's device name; unset means the
	// system default. A device that's no longer there falls back to the
	// default too.
	AudioInput  string `toml:"audio_input,omitempty"`
	AudioOutput string `toml:"audio_output,omitempty"`
	// ScreenShareAudioDisabled is persisted from the call menu's desktop
	// audio toggle; unset means sharing the screen also sends what other
	// applications are playing.
	ScreenShareAudioDisabled bool `toml:"screen_share_audio_disabled,omitempty"`
	// ScreenShareAudioVolume is the desktop audio's volume in percent
	// (10-200), persisted from the call's volume slider; unset means 100.
	ScreenShareAudioVolume int `toml:"screen_share_audio_volume,omitempty"`

	// Locked is set while kage is locked, for it to still be after a
	// restart.
	Locked bool `toml:"locked,omitempty"`

	// Path is the state file this was loaded from / would be written to.
	// Not part of the toml shape.
	Path string `toml:"-"`
}

func defaultState() State {
	return State{
		FilePickerSortField: "updated",
	}
}

// statePath returns the state.toml path that sits alongside the config file
// at cfgPath.
func statePath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), "state.toml")
}

// loadState reads the state file next to cfgPath, applying defaults for
// anything unset. A missing file is not an error - it just means no runtime
// state has been persisted yet.
func loadState(cfgPath string) (State, error) {
	st := defaultState()
	st.Path = statePath(cfgPath)
	data, err := os.ReadFile(st.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return st, fmt.Errorf("read state %q: %w", st.Path, err)
	}
	if err := toml.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("parse state %q: %w", st.Path, err)
	}
	return st, nil
}

// writeState writes st to its Path, stripping fields equal to their default
// so state.toml only ever contains settings that differ from default -
// mirrors stripDefaults/writeFileConfig's behavior for config.toml.
func writeState(st State) error {
	def := defaultState()
	out := st
	out.Path = ""
	if out.FilePickerSortField == def.FilePickerSortField {
		out.FilePickerSortField = ""
	}
	if len(out.AccountStatuses) == 0 {
		out.AccountStatuses = nil
	}
	if len(out.ReactionEmojiUsage) == 0 {
		out.ReactionEmojiUsage = nil
	}

	data, err := toml.Marshal(out)
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	return writeFileAtomic(st.Path, data, 0o600)
}

// SaveState applies one piece of UI state to the state file next to path.
func SaveState(path string, change ui.StateChange) error {
	if q, ok := change.(ui.VideoQuality); ok {
		return updateConfigFile(path, func(cfg *Config) error {
			cfg.VideoQuality = string(q)
			return nil
		})
	}
	return updateStateFile(path, func(st *State) error {
		switch c := change.(type) {
		case ui.SidebarWidth:
			st.SidebarWidth = int(c)
		case ui.SidebarHidden:
			st.SidebarHidden = bool(c)
		case ui.InputHeight:
			st.InputHeight = int(c)
		case ui.FilePickerSort:
			st.FilePickerSortField, st.FilePickerSortAscending = c.Field, c.Ascending
		case ui.LastChat:
			if st.LastChats == nil {
				st.LastChats = make(map[string]string)
			}
			st.LastChats[c.AccountJID] = c.ChatAddress
		case ui.DefaultAccount:
			st.DefaultAccount = string(c)
		case ui.LastAccount:
			st.LastAccount = string(c)
		case ui.ReactionsSent:
			if st.ReactionEmojiUsage == nil {
				st.ReactionEmojiUsage = make(map[string]int, len(c))
			}
			for _, e := range c {
				st.ReactionEmojiUsage[e]++
			}
		case ui.DesktopAudio:
			st.ScreenShareAudioDisabled = !bool(c)
		case ui.DesktopAudioVolume:
			st.ScreenShareAudioVolume = int(c)
			if c == 100 {
				st.ScreenShareAudioVolume = 0 // the default
			}
		case ui.AudioDeviceChoice:
			if c.Output {
				st.AudioOutput = c.Name
			} else {
				st.AudioInput = c.Name
			}
		default:
			return fmt.Errorf("unknown state change %T", change)
		}
		return nil
	})
}

// SetLocked saves whether kage is locked, in the state file next to path.
func SetLocked(path string, locked bool) error {
	return updateStateFile(path, func(st *State) error {
		st.Locked = locked
		return nil
	})
}
