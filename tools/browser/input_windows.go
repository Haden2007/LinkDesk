//go:build windows

package main

import (
	"encoding/json"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var user32 = windows.NewLazySystemDLL("user32.dll")
var sendInput = user32.NewProc("SendInput")
var getSystemMetrics = user32.NewProc("GetSystemMetrics")

const (
	mouseMove     = 0x0001
	mouseAbsolute = 0x8000
	mouseWheel    = 0x0800
	mouseHWheel   = 0x1000
	keyExtended   = 0x0001
	keyUp         = 0x0002
	keyUnicode    = 0x0004
)

type mouseInput struct {
	X, Y        int32
	Data, Flags uint32
	Time        uint32
	Extra       uintptr
}

type nativeInput struct {
	Kind uint32
	Data mouseInput
}

type keyInput struct {
	Key, Scan uint16
	Flags     uint32
	Time      uint32
	Extra     uintptr
}

type inputEvent struct {
	Kind    string  `json:"kind"`
	Key     uint16  `json:"key"`
	Button  int     `json:"button"`
	Down    bool    `json:"down"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Scroll  int32   `json:"scroll"`
	HScroll int32   `json:"hscroll"`
	Text    string  `json:"text"`
}

type inputState struct {
	mu      sync.Mutex
	keys    [256]bool
	buttons [3]bool
	closed  bool
}

var buttonDownFlags = [...]uint32{0x0002, 0x0020, 0x0008}
var buttonUpFlags = [...]uint32{0x0004, 0x0040, 0x0010}

func issueMouse(flags uint32, x, y int32, data uint32) {
	input := nativeInput{Data: mouseInput{X: x, Y: y, Data: data, Flags: flags}}
	_, _, _ = sendInput.Call(1, uintptr(unsafe.Pointer(&input)), unsafe.Sizeof(input))
}

func issueKey(key uint16, down bool) {
	var flags uint32
	switch key {
	case 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x2D, 0x2E, 0x5B, 0x5C, 0x6F, 0x90, 0xA3, 0xA5:
		flags = keyExtended
	}
	if !down {
		flags |= keyUp
	}
	input := nativeInput{Kind: 1}
	*(*keyInput)(unsafe.Pointer(&input.Data)) = keyInput{Key: key, Flags: flags}
	_, _, _ = sendInput.Call(1, uintptr(unsafe.Pointer(&input)), unsafe.Sizeof(input))
}

func issueText(value string) {
	letters := utf16.Encode([]rune(value))
	if len(letters) == 0 || len(letters) > 96 {
		return
	}
	inputs := make([]nativeInput, len(letters)*2)
	for index, letter := range letters {
		down, up := &inputs[index*2], &inputs[index*2+1]
		down.Kind, up.Kind = 1, 1
		*(*keyInput)(unsafe.Pointer(&down.Data)) = keyInput{Scan: letter, Flags: keyUnicode}
		*(*keyInput)(unsafe.Pointer(&up.Data)) = keyInput{Scan: letter, Flags: keyUnicode | keyUp}
	}
	_, _, _ = sendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
}

func inside(x, y float64) bool {
	return x >= 0 && x <= 1 && y >= 0 && y <= 1
}

func moveMouse(x, y float64) {
	issueMouse(mouseMove|mouseAbsolute, int32(x*65535), int32(y*65535), 0)
}

func (state *inputState) handle(data []byte, pointer bool) {
	var event inputEvent
	if len(data) > 512 || json.Unmarshal(data, &event) != nil || (pointer && event.Kind != "move") {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.closed {
		return
	}
	switch event.Kind {
	case "move":
		if inside(event.X, event.Y) {
			moveMouse(event.X, event.Y)
		}
	case "button":
		button := event.Button
		if button < 0 || button >= len(state.buttons) || state.buttons[button] == event.Down {
			return
		}
		if inside(event.X, event.Y) {
			moveMouse(event.X, event.Y)
		}
		state.buttons[button] = event.Down
		if event.Down {
			issueMouse(buttonDownFlags[button], 0, 0, 0)
		} else {
			issueMouse(buttonUpFlags[button], 0, 0, 0)
		}
	case "wheel":
		if !inside(event.X, event.Y) {
			return
		}
		moveMouse(event.X, event.Y)
		if event.Scroll != 0 {
			issueMouse(mouseWheel, 0, 0, uint32(max(-1200, min(1200, event.Scroll))))
		}
		if event.HScroll != 0 {
			issueMouse(mouseHWheel, 0, 0, uint32(max(-1200, min(1200, event.HScroll))))
		}
	case "key":
		if event.Key > 0 && event.Key < uint16(len(state.keys)) && (event.Down || state.keys[event.Key]) {
			state.keys[event.Key] = event.Down
			issueKey(event.Key, event.Down)
		}
	case "text":
		issueText(event.Text)
	case "release":
		state.releaseLocked()
	}
}

func (state *inputState) releaseLocked() {
	for key, down := range state.keys {
		if down {
			issueKey(uint16(key), false)
			state.keys[key] = false
		}
	}
	for button, down := range state.buttons {
		if down {
			issueMouse(buttonUpFlags[button], 0, 0, 0)
			state.buttons[button] = false
		}
	}
}

func (state *inputState) release() {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.releaseLocked()
}

func (state *inputState) close() {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.closed = true
	state.releaseLocked()
}
