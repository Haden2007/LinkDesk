// Link against the same static library as the Windows streamer. No sockets,
// keyboard hooks, desktop capture, audio playback or remote host are required.
#include "Limelight-internal.h"
#include <stdio.h>
#include <string.h>

static unsigned int disabledCount;
static unsigned int blocked;

static void recordLog(const char* format, ...) {
    if (strstr(format, "LinkDeskViewOnlyV1: input disabled") != NULL) {
        disabledCount++;
    }
}

#define CHECK(expr) do { \
    if (!(expr)) { \
        fprintf(stderr, "FAILED line %d: %s\n", __LINE__, #expr); \
        return 1; \
    } \
} while (0)
#define BLOCK(expr) do { CHECK((expr) == -2); blocked++; } while (0)

int main(void) {
    const unsigned int sessions = 100;
    LiInitializeConnectionCallbacks(&ListenerCallbacks);
    ListenerCallbacks.logMessage = recordLog;
    for (unsigned int i = 0; i < sessions; i++) {
        LiInitializeStreamConfiguration(&StreamConfig);
        CHECK(!StreamConfig.linkdeskViewOnly);
        StreamConfig.linkdeskViewOnly = 1;
        // Alternate the pre-Gen5 and current paths. Neither may require a host.
        AppVersionQuad[0] = (i % 2 == 0) ? 4 : 7;
        CHECK(initializeInputStream() == 0);
        CHECK(startInputStream() == 0);
        CHECK(disabledCount == i + 1);
        BLOCK(LiSendMouseMoveEvent(1, 1));
        BLOCK(LiSendMouseMoveEvent(-1, -1));
        BLOCK(LiSendMousePositionEvent(500, 600, 1920, 1080));
        BLOCK(LiSendMouseMoveAsMousePositionEvent(23, -38, 1920, 1080));
        BLOCK(LiSendMouseButtonEvent(BUTTON_ACTION_PRESS, BUTTON_LEFT));
        BLOCK(LiSendKeyboardEvent('A', KEY_ACTION_DOWN, 0));
        BLOCK(LiSendKeyboardEvent2('B', KEY_ACTION_DOWN, 0, 0));
        BLOCK(LiSendUtf8TextEvent("abc", 3));
        BLOCK(LiSendScrollEvent(1));
        BLOCK(LiSendHighResScrollEvent(10));
        BLOCK(LiSendHScrollEvent(1));
        BLOCK(LiSendHighResHScrollEvent(10));
        BLOCK(LiSendTouchEvent(LI_TOUCH_EVENT_DOWN, 1, 0.5f, 0.5f, 1, 0, 0, 0));
        BLOCK(LiSendPenEvent(LI_TOUCH_EVENT_DOWN, LI_TOOL_TYPE_PEN, 0, 0.5f, 0.5f, 1, 0, 0, 0, 0));
        BLOCK(LiSendControllerEvent(A_FLAG, 0, 0, 0, 0, 0, 0));
        BLOCK(LiSendMultiControllerEvent(0, 1, A_FLAG, 0, 0, 0, 0, 0, 0));
        BLOCK(LiSendControllerArrivalEvent(0, 1, LI_CTYPE_XBOX, A_FLAG, 0));
        BLOCK(LiSendControllerTouchEvent(0, LI_TOUCH_EVENT_DOWN, 1, 0.5f, 0.5f, 1));
        BLOCK(LiSendControllerTouchEvent2(0, LI_TOUCH_EVENT_DOWN, 0, 1, 0.5f, 0.5f, 1));
        BLOCK(LiSendControllerMotionEvent(0, LI_MOTION_TYPE_GYRO, 1, 0, 0));
        BLOCK(LiSendControllerBatteryEvent(0, LI_BATTERY_STATE_DISCHARGING, 84));
        CHECK(stopInputStream() == 0);
        destroyInputStream();
        BLOCK(LiSendKeyboardEvent('A', KEY_ACTION_DOWN, 0));
    }
    printf("PASS: %u viewer sessions, %u rejected input calls\n", sessions, blocked);
    return 0;
}
