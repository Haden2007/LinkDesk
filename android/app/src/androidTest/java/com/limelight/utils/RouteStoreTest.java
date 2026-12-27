package com.limelight.utils;

import android.content.Context;
import android.util.AtomicFile;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.concurrent.atomic.AtomicReference;

/** Isolated migration test. Never access the actual pairing file. */
public final class RouteStoreTest {
    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    public static void run(Context app) throws Exception {
        File temporary = File.createTempFile("routes-test-", ".json", app.getCacheDir());
        AtomicFile testFile = new AtomicFile(temporary);
        try {
            JSONObject legacy = new JSONObject().put("uuid", "pc-a").put("code", "LD-F-original");
            byte[] original = legacy.toString().getBytes(StandardCharsets.UTF_8);
            try (FileOutputStream file = new FileOutputStream(temporary)) {
                file.write(original);
            }
            RouteStore store = new RouteStore(temporary);
            check("LD-F-original".equals(store.snapshot().get("pc-a")), "Legacy entry not found");
            store.remember("pc-a", "LD-D-once");
            store.remember("pc-a", "LD-R-once");
            store.remember("pc-a", "LD-I1-once");
            store.remember("pc-c", "LD-D-once");
            check(Arrays.equals(original, testFile.readFully()), "Temporary access replaced saved invitation");
            store.remember("pc-b", "LD-F-other");
            store.remember("pc-c", "LD-R-legacy");
            String onDisk = new String(testFile.readFully(), StandardCharsets.UTF_8);
            JSONObject saved = new JSONObject(onDisk);
            JSONArray older = saved.getJSONArray("older");
            check("pc-c".equals(saved.getString("uuid")) && older.length() == 2, "Legacy root entry compatibility");
            RouteStore restored = new RouteStore(temporary);
            check(restored.snapshot().newestFirst().equals(Arrays.asList("pc-c", "pc-b", "pc-a")), "Restore order");
            check("LD-F-original".equals(restored.snapshot().get("pc-a")), "Lost original pairing");
            restored.remember("pc-a", "LD-F-rotated");
            restored.forget("pc-b");
            RouteStore reopened = new RouteStore(temporary);
            check("LD-F-rotated".equals(reopened.snapshot().get("pc-a")), "Lost rotated invitation");
            check(reopened.snapshot().get("pc-b") == null, "Removed invitation reappeared");
            check("LD-R-legacy".equals(reopened.snapshot().get("pc-c")), "Removed another pairing");

            Thread[] writers = new Thread[6];
            AtomicReference<Throwable> failed = new AtomicReference<>();
            for (int i = 0; i < writers.length; i++) {
                String uuid = "writer-" + i;
                writers[i] = new Thread(() -> {
                    try {
                        reopened.remember(uuid, "LD-F-" + uuid);
                        reopened.remember(uuid, "LD-D-once");
                    } catch (Throwable failure) {
                        failed.compareAndSet(null, failure);
                    }
                });
                writers[i].start();
            }
            for (Thread writer : writers) writer.join();
            check(failed.get() == null, "Concurrent update failed");
            RouteStore finished = new RouteStore(temporary);
            check(finished.snapshot().newestFirst().size() == writers.length + 2, "Concurrent pairings overwritten");
            for (int i = 0; i < writers.length; i++) {
                check(("LD-F-writer-" + i).equals(finished.snapshot().get("writer-" + i)), "Wrong invitation");
            }
            for (String uuid : finished.snapshot().newestFirst()) finished.forget(uuid);
            check(!temporary.exists() && new RouteStore(temporary).snapshot().newestFirst().isEmpty(), "Forget all");
        } finally {
            testFile.delete();
        }
    }
}
