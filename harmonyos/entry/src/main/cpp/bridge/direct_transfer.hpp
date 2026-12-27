#pragma once

// Included in bridge_napi.cpp beside the original, still supported file API.
// The Go worker owns all network and disk work. NAPI only exchanges bounded
// JSON requests and status snapshots; never trace the request or response.
#ifdef LINKDESK_DIRECT_OHOS
extern "C" char* LDDirectTransfer(char* request) __attribute__((weak));
#endif

napi_value JsDirectTransfer(napi_env env, napi_callback_info info) {
#ifdef LINKDESK_DIRECT_OHOS
    if (LDDirectTransfer != nullptr) {
        size_t argc = 2;
        napi_value args[2] = {};
        size_t bytes = 0;
        bool streamStart = false;
        if (napi_get_cb_info(env, info, &argc, args, nullptr, nullptr) != napi_ok || argc < 1 ||
            (argc == 2 && napi_get_value_bool(env, args[1], &streamStart) != napi_ok) ||
            napi_get_value_string_utf8(env, args[0], nullptr, 0, &bytes) != napi_ok || bytes > 128 * 1024) {
            return MakeString(env, R"({"State":"error","Reason":"invalid"})");
        }
        // Only starts from the stream panel need the extra native gate.
        // Keep cancel/poll available while a session is being torn down.
        if (streamStart) {
            if (!g_connected.load() || g_viewOnly.load()) {
                return MakeString(env, R"({"State":"error","Reason":"controlRequired"})");
            }
#ifdef LINKDESK_IROH_OHOS
            if (g_useIroh.load()) return MakeString(env, R"({"State":"error","Reason":"controlRequired"})");
#endif
        }
        auto request = GetString(env, args[0]);
        if (request.size() != bytes || request.find('\0') != std::string::npos) {
            return MakeString(env, R"({"State":"error","Reason":"invalid"})");
        }
        char* state = LDDirectTransfer(request.data());
        if (state != nullptr) {
            auto reply = MakeString(env, state);
            std::free(state);
            return reply;
        }
    }
#endif
    return MakeString(env, R"({"State":"error","Reason":"unsupported"})");
}
