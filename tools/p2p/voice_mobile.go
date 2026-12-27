//go:build android || openharmony

package main

var mobileVoice voiceClient

func startMobileVoice(mode int) int {
	mobile.Lock()
	defer mobile.Unlock()
	return mobileVoice.start(mobile.conn, mode)
}

func mobileVoiceState(id int) int { return mobileVoice.state(id) }

func stopMobileVoice(id int) {
	if id > 0 {
		mobileVoice.stop(id)
	}
}

func writeMobileVoice(id int, data []byte) bool {
	call := mobileVoice.get(id)
	return call != nil && call.write(data)
}

func readMobileVoice(id int, data []byte) bool {
	call := mobileVoice.get(id)
	return call != nil && call.read(data)
}
