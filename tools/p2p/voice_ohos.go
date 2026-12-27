//go:build openharmony && cgo

package main

import "C"
import "unsafe"

//export LDVoiceStart
func LDVoiceStart(mode C.int) C.int { return C.int(startMobileVoice(int(mode))) }

//export LDTalkStart
func LDTalkStart(code *C.char) C.int {
	if code == nil {
		return 0
	}
	mobile.Lock()
	defer mobile.Unlock()
	if mobile.cancel != nil {
		return 0
	}
	return C.int(mobileVoice.startTalk(C.GoString(code), ""))
}

//export LDVoiceChallenge
func LDVoiceChallenge(id C.int, data unsafe.Pointer, size C.int) C.int {
	if data == nil || size != 32 || id <= 0 {
		return 0
	}
	if call := mobileVoice.get(int(id)); call != nil {
		if challenge := call.takeChallenge(); len(challenge) == 32 {
			copy(unsafe.Slice((*byte)(data), 32), challenge)
			return 1
		}
	}
	return 0
}

//export LDVoiceProof
func LDVoiceProof(id C.int, data unsafe.Pointer, size C.int) {
	if id <= 0 || size < 0 || size > maxProofBytes || (size > 0 && data == nil) {
		return
	}
	if call := mobileVoice.get(int(id)); call != nil {
		// The C++ buffer expires on return, before the network worker reads it.
		call.submitProof(append([]byte(nil), unsafe.Slice((*byte)(data), size)...))
	}
}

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
