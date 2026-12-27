package com.limelight.utils;

import android.util.AtomicFile;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.List;

/** Stores peer invitations only in the app's private no-backup directory. */
final class RouteStore {
    private final AtomicFile file;
    private DirectRoutes routes;

    RouteStore(File path) {
        file = new AtomicFile(path);
    }

    synchronized DirectRoutes snapshot() {
        if (routes != null) return routes;
        DirectRoutes loaded = new DirectRoutes();
        try {
            JSONObject root = new JSONObject(new String(file.readFully(), StandardCharsets.UTF_8));
            JSONArray older = root.optJSONArray("older");
            if (older != null) {
                for (int index = older.length() - 1; index >= 0; index--) {
                    JSONObject entry = older.optJSONObject(index);
                    if (entry != null) loaded = add(loaded, entry);
                }
            }
            // A 0.6.44 file contains this single entry and no array.
            loaded = add(loaded, root);
        } catch (IOException | JSONException ignored) {
            // A first launch or an unreadable file must never pair a new PC.
        }
        routes = loaded;
        return routes;
    }

    private static DirectRoutes add(DirectRoutes previous, JSONObject entry) {
        if (!(entry.opt("uuid") instanceof String) || !(entry.opt("code") instanceof String)) return previous;
        return previous.remember(entry.optString("uuid"), entry.optString("code"));
    }

    synchronized void remember(String uuid, String code) {
        save(snapshot().remember(uuid, code));
    }

    synchronized void forget(String uuid) {
        save(snapshot().forget(uuid));
    }

    private void save(DirectRoutes next) {
        if (next == routes) return;
        List<String> peers = next.newestFirst();
        if (peers.isEmpty()) {
            file.delete();
            routes = next;
            return;
        }
        FileOutputStream output = null;
        try {
            JSONObject root = entry(next, peers.get(0));
            if (peers.size() > 1) {
                JSONArray older = new JSONArray();
                for (int i = 1; i < peers.size(); i++) older.put(entry(next, peers.get(i)));
                root.put("older", older);
            }
            output = file.startWrite();
            output.write(root.toString().getBytes(StandardCharsets.UTF_8));
            file.finishWrite(output);
            routes = next;
        } catch (IOException | JSONException ignored) {
            if (output != null) file.failWrite(output);
        }
    }

    private static JSONObject entry(DirectRoutes snapshot, String uuid) throws JSONException {
        return new JSONObject().put("uuid", uuid).put("code", snapshot.get(uuid));
    }
}
