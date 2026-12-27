#pragma once
#include <string>

namespace ldvoice {
// Start only asks the connected desktop. Open is allowed after both the
// OS microphone permission and host authorization are available.
int Start(int mode);
int StartTalk(std::string code, const std::string& pairedIdentity);
bool IsTalkOnly(int id = 0);
void EndRemoteMic();
int State(int id);
bool Open(int id);
bool Mute(int id, bool mute);
void End(int id = 0);
}
