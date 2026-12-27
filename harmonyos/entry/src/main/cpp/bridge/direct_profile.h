#pragma once

#include <atomic>
#include <memory>
#include <mutex>
#include <string>

// The controller visits different PCs through the same loopback address.
// A one-off invitation must never replace the saved PC's certificate pin.
// Keep this policy independent of the TLS implementation.
namespace direct_profile {
struct Session {
    explicit Session(bool temporary) : guest(temporary) {}
    const bool guest;
    std::mutex mutex;
    bool active = true;
    std::string pin;
};
using Token = std::shared_ptr<Session>;
inline Token live;
inline thread_local const Token* worker = nullptr;

inline bool Direct(const std::string& host) { return host == "127.0.0.2"; }
inline Token Capture() { return worker ? *worker : std::atomic_load(&live); }

// An N-API job may be picked up after disconnect or after another PC has
// connected. Always bind it to the session which submitted the operation.
class Operation {
    const Token* previous;
    const Token captured;
public:
    explicit Operation(const Token& token) : previous(worker), captured(token) { worker = &captured; }
    Operation(const Operation&) = delete;
    Operation& operator=(const Operation&) = delete;
    ~Operation() { worker = previous; }
};

inline void Change(Token next) {
    auto prev = std::atomic_exchange(&live, std::move(next));
    if (prev) {
        std::lock_guard<std::mutex> lock(prev->mutex);
        prev->active = false;
        prev->pin.clear();
    }
}
inline void Start(bool guest) { Change(std::make_shared<Session>(guest)); }
inline void Stop() { Change(nullptr); }

inline bool Current(const std::string& host) {
    if (!Direct(host)) return true;
    const auto token = Capture();
    return token && token == std::atomic_load(&live);
}

// Reusing 127.0.0.2 must not let a stale stream sign for the next PC.
// Only the TLS verifier marks an existing direct session as authenticated.
inline void Verified(const std::string& host, const std::string& fingerprint) {
    if (!Direct(host)) return;
    const auto token = Capture();
    if (!token || token->guest) return;
    std::lock_guard<std::mutex> lock(token->mutex);
    if (token->active && token == std::atomic_load(&live)) token->pin = fingerprint;
}

inline bool CanSign(const std::string& fingerprint) {
    const auto token = Capture();
    if (!token || token->guest || fingerprint.empty()) return false;
    std::lock_guard<std::mutex> lock(token->mutex);
    return token->active && token == std::atomic_load(&live) && token->pin == fingerprint;
}

template<class Reader>
inline std::string Read(const std::string& host, Reader persisted) {
    if (!Direct(host)) return persisted();
    const auto token = Capture();
    if (!token) return {};
    std::lock_guard<std::mutex> lock(token->mutex);
    if (!token->active || token != std::atomic_load(&live)) return {};
    return token->guest ? token->pin : persisted();
}

template<class Writer>
inline bool Save(const std::string& host, const std::string& value, Writer persist) {
    if (value.empty()) return false;
    if (!Direct(host)) return persist();
    const auto token = Capture();
    if (!token) return false;
    std::lock_guard<std::mutex> lock(token->mutex);
    if (!token->active || token != std::atomic_load(&live)) return false;
    if (!token->guest) return persist();
    if (!token->pin.empty() && token->pin != value) return false;
    token->pin = value;
    return true;
}
}  // namespace direct_profile
