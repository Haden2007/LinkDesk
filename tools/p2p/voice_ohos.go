//go:build openharmony && cgo

package main

import "C"
import "unsafe"

//export LDVoiceStart
func LDVoiceStart(mode C.int) C.int { return C.int(startMobileVoice(int(mode))) }

//export LDVoiceState
func LDVoiceState(id C.int) C.int { return C.int(mobileVoiceState(int(id))) }

//export LDVoiceStop
func LDVoiceStop(id C.int) { stopMobileVoice(int(id)) }

//export LDVoiceWrite
func LDVoiceWrite(id C.int, data unsafe.Pointer, size C.int) C.int {
	if data != nil && size == voiceBytes && writeMobileVoice(int(id), unsafe.Slice((*byte)(data), voiceBytes)) {
		return 1
	}
	return 0
}

//export LDVoiceRead
func LDVoiceRead(id C.int, data unsafe.Pointer, size C.int) C.int {
	if data != nil && size == voiceBytes && readMobileVoice(int(id), unsafe.Slice((*byte)(data), voiceBytes)) {
		return 1
	}
	return 0
}
