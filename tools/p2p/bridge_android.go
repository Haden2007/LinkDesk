//go:build android && cgo

package main

/*
#include <jni.h>
#include <stdlib.h>

static inline const char *DirectGetString(JNIEnv *env, jstring value) {
	return (*env)->GetStringUTFChars(env, value, NULL);
}
static inline void DirectReleaseString(JNIEnv *env, jstring value, const char *chars) {
	(*env)->ReleaseStringUTFChars(env, value, chars);
}
static inline jstring DirectNewString(JNIEnv *env, const char *chars) {
	return (*env)->NewStringUTF(env, chars);
}
static inline jsize DirectArrayLength(JNIEnv *env, jbyteArray data) {
	return data != NULL ? (*env)->GetArrayLength(env, data) : 0;
}
static inline void DirectCopyArray(JNIEnv *env, jbyteArray data, jsize length, jbyte *into) {
	(*env)->GetByteArrayRegion(env, data, 0, length, into);
}
static inline void DirectFillArray(JNIEnv *env, jbyteArray data, jsize length, const jbyte *from) {
	(*env)->SetByteArrayRegion(env, data, 0, length, from);
}
*/
import "C"

import (
	"strconv"
	"sync/atomic"
	"unsafe"
)

//export Java_com_limelight_utils_LinkDeskDirect_nativeProbeFixedInvitation
func Java_com_limelight_utils_LinkDeskDirect_nativeProbeFixedInvitation(env *C.JNIEnv, _ C.jclass, code C.jstring) C.jint {
	chars := C.DirectGetString(env, code)
	if chars == nil {
		return -1
	}
	invitation := C.GoString(chars)
	C.DirectReleaseString(env, code, chars)
	return C.jint(probeMobileFixedInvitation(invitation))
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeStart
func Java_com_limelight_utils_LinkDeskDirect_nativeStart(env *C.JNIEnv, _ C.jclass, code C.jstring) C.jint {
	chars := C.DirectGetString(env, code)
	if chars == nil {
		return 1
	}
	invitation := C.GoString(chars)
	C.DirectReleaseString(env, code, chars)
	return C.jint(startMobileDirect(invitation))
}

func androidConnectionArgs(env *C.JNIEnv, code, path C.jstring) (string, string, bool) {
	if code == 0 || path == 0 {
		return "", "", false
	}
	chars := C.DirectGetString(env, code)
	if chars == nil {
		return "", "", false
	}
	defer C.DirectReleaseString(env, code, chars)
	program := C.DirectGetString(env, path)
	if program == nil {
		return "", "", false
	}
	defer C.DirectReleaseString(env, path, program)
	return C.GoString(chars), C.GoString(program), true
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeStartWithRelay
func Java_com_limelight_utils_LinkDeskDirect_nativeStartWithRelay(env *C.JNIEnv, _ C.jclass, code, path C.jstring) C.jint {
	invitation, program, ok := androidConnectionArgs(env, code, path)
	if !ok {
		return 1
	}
	return C.jint(startMobileDirectWithRelay(invitation, program))
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeTalkStart
func Java_com_limelight_utils_LinkDeskDirect_nativeTalkStart(env *C.JNIEnv, _ C.jclass, code, path C.jstring) C.jint {
	invitation, program, ok := androidConnectionArgs(env, code, path)
	if !ok {
		return 0
	}
	mobile.Lock()
	defer mobile.Unlock()
	if mobile.cancel != nil {
		return 0
	}
	return C.jint(mobileVoice.startTalk(invitation, program))
}

//export Java_com_limelight_utils_LinkDeskDirect_nativePoll
func Java_com_limelight_utils_LinkDeskDirect_nativePoll(env *C.JNIEnv, _ C.jclass) C.jstring {
	state := C.CString(pollMobileDirect())
	defer C.free(unsafe.Pointer(state))
	return C.DirectNewString(env, state)
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeStop
func Java_com_limelight_utils_LinkDeskDirect_nativeStop(env *C.JNIEnv, class C.jclass) {
	stopMobileDirect()
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeFileStart
func Java_com_limelight_utils_LinkDeskDirect_nativeFileStart(env *C.JNIEnv, _ C.jclass, upload C.jboolean, path C.jstring, partialPath C.jstring, folder C.jboolean) C.jint {
	chars := C.DirectGetString(env, path)
	if chars == nil {
		return 1
	}
	location := C.GoString(chars)
	C.DirectReleaseString(env, path, chars)
	partial := C.DirectGetString(env, partialPath)
	if partial == nil {
		return 1
	}
	defer C.DirectReleaseString(env, partialPath, partial)
	return C.jint(startMobileFile(upload != 0, location, C.GoString(partial), folder != 0))
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeFilePoll
func Java_com_limelight_utils_LinkDeskDirect_nativeFilePoll(env *C.JNIEnv, _ C.jclass) C.jstring {
	state := C.CString(pollMobileFile())
	defer C.free(unsafe.Pointer(state))
	return C.DirectNewString(env, state)
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeFileCancel
func Java_com_limelight_utils_LinkDeskDirect_nativeFileCancel(env *C.JNIEnv, _ C.jclass, discardPartial C.jboolean) {
	cancelMobileFile(discardPartial != 0)
}

// Restrict this bridge to text. The native transfer worker already binds a
// request to its original QUIC connection and checks cancellation before
// transmitting the text, including while waiting for a permission response.
var androidClipboard tabletTransfers
var androidClipboardID atomic.Int64

//export Java_com_limelight_utils_LinkDeskDirect_nativeClipboardStart
func Java_com_limelight_utils_LinkDeskDirect_nativeClipboardStart(env *C.JNIEnv, _ C.jclass, upload C.jboolean, value C.jbyteArray) C.jlong {
	length := C.DirectArrayLength(env, value)
	req := tabletRequest{Op: "readText"}
	if upload != 0 {
		if length <= 0 || length > maxClipboard {
			return 0
		}
		text := make([]byte, int(length))
		C.DirectCopyArray(env, value, length, (*C.jbyte)(unsafe.Pointer(&text[0])))
		req.Op, req.Text = "sendText", string(text)
	} else if length != 0 {
		return 0
	}
	id := androidClipboardID.Add(1)
	req.ID = strconv.FormatInt(id, 16)
	mobile.Lock()
	conn := mobile.conn
	mobile.Unlock()
	if androidClipboard.dispatch(conn, req).State != "running" {
		return 0
	}
	return C.jlong(id)
}

// The poll result is the received UTF-8 length, zero for a completed send,
// -1 for pending, -2 for unavailable, or -3 for other failures.
//
//export Java_com_limelight_utils_LinkDeskDirect_nativeClipboardPoll
func Java_com_limelight_utils_LinkDeskDirect_nativeClipboardPoll(env *C.JNIEnv, _ C.jclass, id C.jlong, buffer C.jbyteArray) C.jint {
	if id <= 0 {
		return -3
	}
	mobile.Lock()
	conn := mobile.conn
	mobile.Unlock()
	reply := androidClipboard.control(conn, tabletRequest{Op: "poll", ID: strconv.FormatInt(int64(id), 16)})
	switch reply.State {
	case "running":
		return -1
	case "complete":
		if reply.Text == "" {
			return 0
		}
		if len(reply.Text) <= int(C.DirectArrayLength(env, buffer)) {
			text := []byte(reply.Text)
			C.DirectFillArray(env, buffer, C.jsize(len(text)), (*C.jbyte)(unsafe.Pointer(&text[0])))
			return C.jint(len(text))
		}
	case "error":
		if reply.Reason == "clipboardUnavailable" {
			return -2
		}
	}
	return -3
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeClipboardCancel
func Java_com_limelight_utils_LinkDeskDirect_nativeClipboardCancel(env *C.JNIEnv, _ C.jclass, id C.jlong) {
	if id <= 0 {
		return
	}
	request := tabletRequest{Op: "cancel", ID: strconv.FormatInt(int64(id), 16)}
	androidClipboard.control(nil, request)
	// Discard a completion that raced cancellation without exposing its text.
	request.Op = "poll"
	androidClipboard.control(nil, request)
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeVoiceStart
func Java_com_limelight_utils_LinkDeskDirect_nativeVoiceStart(env *C.JNIEnv, _ C.jclass, mode C.jint) C.jint {
	return C.jint(startMobileVoice(int(mode)))
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeVoiceState
func Java_com_limelight_utils_LinkDeskDirect_nativeVoiceState(env *C.JNIEnv, _ C.jclass, id C.jint) C.jint {
	return C.jint(mobileVoiceState(int(id)))
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeVoiceChallenge
func Java_com_limelight_utils_LinkDeskDirect_nativeVoiceChallenge(env *C.JNIEnv, _ C.jclass, id C.jint, buffer C.jbyteArray) C.jboolean {
	if id <= 0 || C.DirectArrayLength(env, buffer) != 32 {
		return 0
	}
	if call := mobileVoice.get(int(id)); call != nil {
		if value := call.takeChallenge(); len(value) == 32 {
			C.DirectFillArray(env, buffer, 32, (*C.jbyte)(unsafe.Pointer(&value[0])))
			return 1
		}
	}
	return 0
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeVoiceProof
func Java_com_limelight_utils_LinkDeskDirect_nativeVoiceProof(env *C.JNIEnv, _ C.jclass, id C.jint, data C.jbyteArray) {
	size := C.DirectArrayLength(env, data)
	if id <= 0 || size < 0 || size > maxProofBytes {
		return
	}
	if call := mobileVoice.get(int(id)); call != nil {
		signature := make([]byte, int(size))
		if size != 0 {
			C.DirectCopyArray(env, data, size, (*C.jbyte)(unsafe.Pointer(&signature[0])))
		}
		call.submitProof(signature)
	}
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeVoiceStop
func Java_com_limelight_utils_LinkDeskDirect_nativeVoiceStop(env *C.JNIEnv, _ C.jclass, id C.jint) {
	stopMobileVoice(int(id))
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeVoiceWrite
func Java_com_limelight_utils_LinkDeskDirect_nativeVoiceWrite(env *C.JNIEnv, _ C.jclass, id C.jint, pcm C.jbyteArray) C.jboolean {
	if id <= 0 || C.DirectArrayLength(env, pcm) != voiceBytes {
		return 0
	}
	var frame [voiceBytes]byte
	C.DirectCopyArray(env, pcm, voiceBytes, (*C.jbyte)(unsafe.Pointer(&frame[0])))
	if writeMobileVoice(int(id), frame[:]) {
		return 1
	}
	return 0
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeVoiceRead
func Java_com_limelight_utils_LinkDeskDirect_nativeVoiceRead(env *C.JNIEnv, _ C.jclass, id C.jint, pcm C.jbyteArray) C.jboolean {
	if id <= 0 || C.DirectArrayLength(env, pcm) != voiceBytes {
		return 0
	}
	var frame [voiceBytes]byte
	if !readMobileVoice(int(id), frame[:]) {
		return 0
	}
	C.DirectFillArray(env, pcm, voiceBytes, (*C.jbyte)(unsafe.Pointer(&frame[0])))
	return 1
}
