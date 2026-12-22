// Package screenrec records the screen on macOS: ScreenCaptureKit captures,
// VideoToolbox encodes in hardware and AVAssetWriter writes a fragmented MP4
// that stays playable up to the last fragment if the app or the machine dies.
// Frames never cross into Go: Go starts and stops a recording, and hears of it
// through events. The implementation is the Swift package in swift/ (see
// AGENTS.md); screenrec_native.go is generated from this file.
package screenrec

import (
	"context"

	"github.com/egoist/mygo/native"
)

var (
	// ErrBusy: a recording, or the area picker, is already running.
	ErrBusy = native.NewError("busy")
	// ErrNoPermission: macOS has not allowed Picman to record the screen.
	// The system prompt or System Settings has been opened.
	ErrNoPermission = native.NewError("no_permission")
	// ErrNoMicrophone: the microphone was asked for and is not allowed, or
	// not available on this system.
	ErrNoMicrophone = native.NewError("no_microphone")
	// ErrNoDisplay: the display to record is not connected.
	ErrNoDisplay = native.NewError("no_display")
	// ErrNotRecording: there is no recording to pause or stop.
	ErrNotRecording = native.NewError("not_recording")
	// ErrUnreadable: a file holds no playable video.
	ErrUnreadable = native.NewError("unreadable")
)

// Codec is the video codec of a recording.
type Codec string

const (
	// HEVC (H.265) makes the smallest files; every Apple Silicon Mac encodes
	// it in hardware.
	HEVC Codec = "hevc"
	// H264 plays everywhere, at about 1.5x the size of HEVC.
	H264 Codec = "h264"
)

// State is where the recorder is.
type State string

const (
	Idle      State = "idle"
	Selecting State = "selecting" // the area picker is on screen
	Starting  State = "starting"
	Recording State = "recording"
	Paused    State = "paused"
	Finishing State = "finishing" // writing the end of the file
)

// EventKind says what an Event reports.
type EventKind string

const (
	// EventState: the recorder moved to Event.State.
	EventState EventKind = "state"
	// EventSaved: the recording was saved at Event.Path.
	EventSaved EventKind = "saved"
	// EventFailed: the recording could not start or be saved; Event.Message
	// says why, and Event.Path names any file that was kept.
	EventFailed EventKind = "failed"
	// EventCancelled: the area picker was dismissed.
	EventCancelled EventKind = "cancelled"
	// EventWarning: something happened that the user should know of, while
	// the recording goes on.
	EventWarning EventKind = "warning"
)

// Display is a connected screen.
type Display struct {
	ID   int64
	Name string
	// Width and Height are in points; PixelWidth and PixelHeight are what a
	// full-resolution recording of it measures.
	Width, Height           float64
	PixelWidth, PixelHeight int
	Main                    bool
}

// Options configure a recording.
type Options struct {
	// Dir is the folder the recording goes in, BaseName its file name
	// without extension. While recording, the file is named
	// "<BaseName>（录制中）.mp4"; it is renamed when saved.
	Dir, BaseName string
	FPS           int
	// MaxLongEdge caps the longer side of the video in pixels; 0 keeps the
	// screen's own resolution.
	MaxLongEdge int
	// BitsPerPixel sets the average bit rate: width × height × 30 ×
	// BitsPerPixel × (FPS/30)^0.6 bits per second (see Bitrate). Still
	// screens use far less.
	BitsPerPixel float64
	Codec        Codec
	Cursor       bool
	SystemAudio  bool
	Microphone   bool
	// Display, when not 0, records that whole display without showing the
	// area picker.
	Display int64
}

// Event reports a change in the recorder.
type Event struct {
	Kind    EventKind
	State   State
	Path    string
	Message string
	// Width, Height and Bitrate describe the video being written; Display
	// names the screen.
	Width, Height int
	Bitrate       int
	Display       string
}

// Status is a snapshot of the recording.
type Status struct {
	State State
	// Elapsed is the recorded time in seconds, pauses left out.
	Elapsed float64
	// Bytes is the size written so far.
	Bytes int64
	Path  string
	// Dropped counts frames the encoder had no room for.
	Dropped int
}

// Caps says what this system can record.
type Caps struct {
	HEVC        bool
	SystemAudio bool
	// Microphone needs macOS 15 and a usage description in Info.plist.
	Microphone bool
}

// Probe describes a movie file.
type Probe struct {
	// Duration in seconds.
	Duration      float64
	VideoTracks   int
	AudioTracks   int
	Width, Height int
}

// Synthetic configures a test recording made of generated frames, written
// through the same writer as screen recordings.
type Synthetic struct {
	Dir, BaseName      string
	Width, Height, FPS int
	Frames             int
	Codec              Codec
	BitsPerPixel       float64
	// Abandon leaves the recording unfinished, as a crash would: the frames
	// are flushed to disk and the in-progress file's path is returned.
	Abandon bool
}

// Recorder records the screen. Make one with NewRecorder and keep it.
//
//mygo:native
type Recorder interface {
	// Caps reports what this system can record.
	Caps() (Caps, error)
	// Permission reports whether Picman may record the screen. With request,
	// a missing permission opens the system prompt (or System Settings).
	Permission(request bool) (bool, error)
	// Displays lists the connected screens, the main one first.
	//
	//mygo:mainthread
	Displays() ([]Display, error)
	// Begin starts a recording: it shows the area picker on every screen
	// (click a screen to record all of it, drag to record an area, Esc to
	// cancel), unless opts.Display names a screen. onEvent hears of every
	// change until the recording is saved, failed or cancelled.
	//
	//mygo:mainthread
	Begin(opts Options, onEvent func(Event)) error
	// SetPaused pauses or resumes the recording.
	//
	//mygo:mainthread
	SetPaused(paused bool) error
	// Stop ends the recording and saves it; EventSaved follows.
	//
	//mygo:mainthread
	Stop() error
	// Cancel dismisses the area picker.
	//
	//mygo:mainthread
	Cancel() error
	// Status is a snapshot of the recording.
	Status() (Status, error)
	// Repair turns a recording left unfinished by a crash into a regular
	// movie at dst, without re-encoding.
	Repair(ctx context.Context, src, dst string) (Probe, error)
	// Probe reads a movie's duration and tracks.
	Probe(ctx context.Context, path string) (Probe, error)
	// WriteSynthetic writes a test recording and returns its path.
	WriteSynthetic(ctx context.Context, opts Synthetic) (string, error)
}
