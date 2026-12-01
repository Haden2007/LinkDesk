#ifndef MOONLIGHT_OHOS_VIDEODEC_H
#define MOONLIGHT_OHOS_VIDEODEC_H

#include "Limelight.h"

#include <cstdint>
#include <string>

namespace videodec {

void SetSurfaceId(const std::string& surfaceId);
bool Setup(int videoFormat, int width, int height, int fps);
bool Submit(PDECODE_UNIT du);
uint64_t RenderedFrames();
uint64_t LastRenderUs();
void Start();
void SetOutputOptions(bool fullRange, bool stretch);
void Stop();
void Cleanup();
bool IsReady();

} // namespace videodec

#endif
