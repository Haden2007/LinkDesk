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
*/
import "C"

import "unsafe"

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

//export Java_com_limelight_utils_LinkDeskDirect_nativeClipboardText
func Java_com_limelight_utils_LinkDeskDirect_nativeClipboardText(env *C.JNIEnv, _ C.jclass) C.jstring {
	state := C.CString(mobileClipboardText())
	defer C.free(unsafe.Pointer(state))
	return C.DirectNewString(env, state)
}

//export Java_com_limelight_utils_LinkDeskDirect_nativeSubmitClipboard
func Java_com_limelight_utils_LinkDeskDirect_nativeSubmitClipboard(env *C.JNIEnv, _ C.jclass, value C.jbyteArray) C.jint {
	length := C.DirectArrayLength(env, value)
	if length <= 0 || length > maxClipboard {
		return 2
	}
	text := make([]byte, int(length))
	C.DirectCopyArray(env, value, length, (*C.jbyte)(unsafe.Pointer(&text[0])))
	return C.jint(mobileSubmitClipboard(text))
}
