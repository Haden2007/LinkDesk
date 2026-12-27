//go:build openharmony && cgo

package main

import "C"

//export LDHapReview
func LDHapReview(op C.int, value *C.char) *C.char {
	return C.CString(mobileHapReview(int(op), C.GoString(value)))
}

//export LDResetSignalNetwork
func LDResetSignalNetwork() { resetMobileSignalNetwork() }

//export LDFixedOrigin
func LDFixedOrigin(code *C.char) *C.char {
	return C.CString(fixedDiagnosticOrigin(C.GoString(code)))
}

//export LDProbeFixedInvitation
func LDProbeFixedInvitation(code *C.char) C.int {
	return C.int(probeMobileFixedInvitation(C.GoString(code)))
}

//export LDDirectStart
func LDDirectStart(code *C.char) C.int {
	return C.int(startMobileDirect(C.GoString(code)))
}

//export LDDirectPoll
func LDDirectPoll() *C.char { return C.CString(pollMobileDirect()) }

//export LDDirectStop
func LDDirectStop() { stopMobileDirect() }

//export LDDirectRttMs
func LDDirectRttMs() C.int { return C.int(mobileDirectRttMs()) }

//export LDDirectFileStart
func LDDirectFileStart(upload C.int, path *C.char) C.int {
	return C.int(startMobileFile(upload != 0, C.GoString(path), "", false))
}

//export LDDirectFilePoll
func LDDirectFilePoll() *C.char { return C.CString(pollMobileFile()) }

//export LDDirectFileCancel
func LDDirectFileCancel() { cancelMobileFile(true) }

var tabletDirectTransfers tabletTransfers

//export LDDirectTransfer
func LDDirectTransfer(request *C.char) *C.char {
	mobile.Lock()
	conn := mobile.conn
	mobile.Unlock()
	return C.CString(tabletDirectTransfers.command(conn, C.GoString(request)))
}
