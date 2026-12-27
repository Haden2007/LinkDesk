// Compile with -I pointing at the patched host src directory. The fixture
// uses opaque, fake identities. TLS and certificate parsing remain unchanged.
#include "linkdesk_pairing.h"
#include <boost/property_tree/json_parser.hpp>
#include <cassert>
#include <iostream>
#include <sstream>
#include <vector>

struct Client {
    std::string cert;
    std::string uuid;
    bool enabled;
};

struct Stored {
    std::string cert, uuid, name;
    bool enabled;
};

static Stored read(const std::string &json) {
    std::istringstream input(json);
    boost::property_tree::ptree row;
    boost::property_tree::read_json(input, row);
    return linkdesk_pairing::read_record<Stored>(row);
}

int main() {
    using linkdesk_pairing::lookup;
    auto legacy = read(R"({"cert":"valid","uuid":"old-id"})");
    assert(legacy.enabled && legacy.name.empty() && legacy.uuid == "old-id");
    assert(!read(R"({"uuid":"bad"})").enabled);
    for (const auto &json : {
             R"({"cert":"held"})", R"({"cert":"held","uuid":null})",
             R"({"cert":"held","uuid":""})", R"({"cert":"held","uuid":" "})",
             R"({"cert":"held","uuid":"1","enabled":"invalid"})",
             R"({"cert":"held","uuid":"1","enabled":false})",
             R"({"cert":"held","uuid":"1","enabled":true,"enabled":false})",
             R"({"cert":"held","uuid":"1","uuid":"2"})"}) {
        auto broken = read(json);
        assert(!broken.enabled && broken.cert == "held");
        std::vector<Stored> records {broken, legacy};
        const auto held = lookup(records, "held");
        assert(held && held->empty());
        assert(lookup(records, "valid") == "old-id");
    }
    std::vector<Client> clients;
    auto enroll = [&](std::string cert) {
        if (auto known = lookup(clients, cert)) return *known;
        auto id = "id-" + std::to_string(clients.size());
        clients.push_back({cert, id, true});
        return id;
    };
    assert(enroll("").empty());
    assert(enroll("tablet") == "id-0");
    for (int i = 0; i < 1000; ++i) {
        assert(enroll("tablet") == "id-0");
        assert(clients.size() == 1);
    }
    assert(enroll("phone") == "id-1");
    assert(enroll("Tablet") == "id-2");
    clients[0].enabled = false;
    assert(enroll("tablet").empty());
    assert(!clients[0].enabled && clients.size() == 3);
    clients.push_back({"tablet", "other", true});
    assert(enroll("tablet").empty());
    clients[0].enabled = true;
    assert(enroll("tablet").empty());
    clients.back().enabled = false;
    assert(enroll("tablet").empty());
    clients[2].uuid.clear();
    assert(enroll("Tablet").empty());
    assert(enroll("phone") == "id-1");
    assert(clients.size() == 4);
    std::cout << "PASS 1000 reconnects, separate clients, disabled, ambiguous and incomplete records\n";
}
