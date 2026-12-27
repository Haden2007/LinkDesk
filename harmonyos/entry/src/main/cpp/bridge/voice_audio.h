#pragma once

namespace ldvoice {
// Start only asks the connected desktop. Open is allowed after both the
// OS microphone permission and the desktop's one-shot grant are available.
int Start(int mode);
int State(int id);
bool Open(int id);
bool Mute(int id, bool mute);
void End(int id = 0);
}
