package com.limelight.utils;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.Intent;
import android.net.Uri;
import android.os.SystemClock;
import android.provider.DocumentsContract;
import android.widget.ProgressBar;
import android.widget.Toast;
import com.limelight.R;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.atomic.AtomicBoolean;
import org.json.JSONException;
import org.json.JSONObject;

public final class LinkDeskFiles {
    private static final int OPEN_SOURCE = 6120;
    private static final int SAVE_DOWNLOAD = 6121;
    private static final int SAVE_FOLDER = 6122;
    private static final int OPEN_FOLDER = 6123;
    private static final int OPEN_BATCH = 6124;
    private static final long MAX_FILE = 32L << 30;
    private static final long DIRECT_RECONNECT_TIMEOUT_MS = 65_000;
    private static final AtomicBoolean nativeTransferBusy = new AtomicBoolean();
    private final Activity activity;
    private final Runnable changed;
    private Job job;
    private boolean choosing;
    private File verifiedDownload;
    private UploadSelection uploadSelection;

    private enum TransferType {
        FILE(false, R.string.linkdesk_file_upload, R.string.linkdesk_file_uploaded,
                R.string.linkdesk_file_upload_interrupted),
        FOLDER(true, R.string.linkdesk_folder_upload, R.string.linkdesk_folder_uploaded,
                R.string.linkdesk_folder_upload_interrupted),
        BATCH(true, R.string.linkdesk_batch_upload, R.string.linkdesk_batch_uploaded,
                R.string.linkdesk_batch_upload_interrupted);

        final boolean archive;
        final int uploadTitle;
        final int uploaded;
        final int uploadInterrupted;

        TransferType(boolean archive, int uploadTitle, int uploaded, int uploadInterrupted) {
            this.archive = archive;
            this.uploadTitle = uploadTitle;
            this.uploaded = uploaded;
            this.uploadInterrupted = uploadInterrupted;
        }
    }

    private static final class TransferPeer {
        final String uuid;
        final String invitation;

        TransferPeer(String uuid, String invitation) {
            this.uuid = uuid;
            this.invitation = invitation;
        }
    }

    private static final class UploadSelection {
        final File file;
        final TransferPeer peer;

        UploadSelection(File file, TransferPeer peer) {
            this.file = file;
            this.peer = peer;
        }
    }

    private static final class Job {
        final AtomicBoolean cancelled = new AtomicBoolean();
        volatile boolean discardPartial;
        AlertDialog dialog;
        ProgressBar bar;
        boolean folder;
    }

    public LinkDeskFiles(Activity activity, Runnable changed) {
        this.activity = activity;
        this.changed = changed;
    }

    public boolean isBusy() {
        return choosing || job != null;
    }

    public void show(String computerUuid) {
        if (isBusy() || computerUuid == null) return;
        String invitation = LinkDeskDirect.codeFor(computerUuid);
        if (invitation == null) return;
        TransferPeer peer = new TransferPeer(computerUuid, invitation);
        File partial = transferCache(computerUuid, invitation, "linkdesk-downloads", ".part");
        File partialFolder = transferCache(computerUuid, invitation, "linkdesk-downloads", ".folder");
        File pendingUpload = transferCache(computerUuid, invitation, "linkdesk-uploads", ".upload");
        File pendingFolder = transferCache(computerUuid, invitation, "linkdesk-uploads", ".folder-upload");
        File pendingBatch = transferCache(computerUuid, invitation, "linkdesk-uploads", ".batch-upload");
        int downloadLabel = partial.length() > 0 ? R.string.linkdesk_file_download_resume : R.string.linkdesk_file_download;
        int folderLabel = partialFolder.length() > 0 ? R.string.linkdesk_folder_resume : R.string.linkdesk_folder_download;
        Map<Integer, Runnable> actions = new LinkedHashMap<>();
        actions.put(downloadLabel, () -> transfer(false, null, partial, peer, TransferType.FILE));
        actions.put(folderLabel, () -> transfer(false, null, partialFolder, peer, TransferType.FOLDER));
        if (pendingUpload.isFile()) {
            actions.put(R.string.linkdesk_file_upload_resume,
                    () -> transfer(true, null, pendingUpload, peer, TransferType.FILE));
        }
        actions.put(R.string.linkdesk_file_upload, () -> chooseUpload(pendingUpload, peer, OPEN_SOURCE));
        if (pendingFolder.isFile()) {
            actions.put(R.string.linkdesk_folder_upload_resume,
                    () -> transfer(true, null, pendingFolder, peer, TransferType.FOLDER));
        }
        actions.put(R.string.linkdesk_folder_upload, () -> chooseUpload(pendingFolder, peer, OPEN_FOLDER));
        if (pendingBatch.isFile()) {
            actions.put(R.string.linkdesk_batch_upload_resume,
                    () -> transfer(true, null, pendingBatch, peer, TransferType.BATCH));
        }
        actions.put(R.string.linkdesk_batch_upload, () -> chooseUpload(pendingBatch, peer, OPEN_BATCH));
        String[] options = new String[actions.size()];
        int index = 0;
        for (int label : actions.keySet()) options[index++] = activity.getString(label);
        Runnable[] callbacks = actions.values().toArray(new Runnable[0]);
        new AlertDialog.Builder(activity)
                .setTitle(R.string.linkdesk_file_transfer)
                .setItems(options, (dialog, which) -> callbacks[which].run()).show();
    }

    private void chooseUpload(File destination, TransferPeer peer, int request) {
        uploadSelection = new UploadSelection(destination, peer);
        if (!choose(request == OPEN_FOLDER ? Intent.ACTION_OPEN_DOCUMENT_TREE : Intent.ACTION_OPEN_DOCUMENT, request)) {
            uploadSelection = null;
        }
    }

    private File transferCache(String computerUuid, String invitation, String folder, String extension) {
        byte[] identity = (computerUuid + "\n" + invitation).getBytes(StandardCharsets.UTF_8);
        byte[] digest;
        try {
            digest = MessageDigest.getInstance("SHA-256").digest(identity);
        } catch (NoSuchAlgorithmException error) {
            throw new IllegalStateException("SHA-256 is required", error);
        }
        StringBuilder name = new StringBuilder(69);
        for (byte value : digest) {
            name.append(Character.forDigit((value >>> 4) & 15, 16));
            name.append(Character.forDigit(value & 15, 16));
        }
        return new File(new File(activity.getCacheDir(), folder), name.append(extension).toString());
    }

    private boolean choose(String action, int request) {
        Intent intent = new Intent(action);
        if (request != SAVE_FOLDER && request != OPEN_FOLDER) {
            intent.addCategory(Intent.CATEGORY_OPENABLE).setType(
                    request == SAVE_DOWNLOAD ? "application/octet-stream" : "*/*");
        }
        if (request == SAVE_DOWNLOAD) intent.putExtra(Intent.EXTRA_TITLE, "LinkDesk-download");
        if (request == OPEN_BATCH) intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
        try {
            activity.startActivityForResult(intent, request);
            choosing = true;
            changed.run();
            return true;
        } catch (ActivityNotFoundException error) {
            notify(R.string.linkdesk_file_picker_unavailable);
            return false;
        }
    }

    public boolean onResult(int request, int result, Intent data) {
        if (request != OPEN_SOURCE && request != SAVE_DOWNLOAD && request != SAVE_FOLDER &&
                request != OPEN_FOLDER && request != OPEN_BATCH) return false;
        choosing = false;
        changed.run();
        Uri uri = result == Activity.RESULT_OK && data != null ? data.getData() : null;
        if (request == OPEN_SOURCE || request == OPEN_FOLDER || request == OPEN_BATCH) {
            UploadSelection selection = uploadSelection;
            uploadSelection = null;
            if (selection != null && result == Activity.RESULT_OK && data != null) {
                List<Uri> sources = request == OPEN_BATCH ? batchUris(data) :
                        uri == null ? Collections.emptyList() : Collections.singletonList(uri);
                if (!sources.isEmpty()) {
                    TransferType type = request == OPEN_BATCH ? TransferType.BATCH :
                            request == OPEN_FOLDER ? TransferType.FOLDER : TransferType.FILE;
                    transfer(true, sources, selection.file, selection.peer, type);
                }
            }
        } else {
            File file = verifiedDownload;
            verifiedDownload = null;
            if (file != null && uri != null) {
                save(file, uri, request == SAVE_FOLDER);
            } else if (file != null) {
                file.delete();
            }
        }
        return true;
    }

    private static List<Uri> batchUris(Intent result) {
        Set<Uri> selection = new LinkedHashSet<>();
        if (result.getData() != null) selection.add(result.getData());
        ClipData batch = result.getClipData();
        if (batch != null) {
            for (int index = 0; index < batch.getItemCount(); index++) {
                Uri item = batch.getItemAt(index).getUri();
                if (item != null) selection.add(item);
            }
        }
        return new ArrayList<>(selection);
    }

    private Job begin(int title, boolean canCancel) {
        Job current = new Job();
        job = current;
        current.bar = new ProgressBar(activity, null, android.R.attr.progressBarStyleHorizontal);
        current.bar.setMax(100);
        AlertDialog.Builder builder = new AlertDialog.Builder(activity).setTitle(title)
                .setView(current.bar).setCancelable(false);
        if (canCancel) builder.setNegativeButton(android.R.string.cancel, null);
        current.dialog = builder.show();
        if (canCancel) {
            current.dialog.getButton(AlertDialog.BUTTON_NEGATIVE).setOnClickListener(button -> {
                current.discardPartial = true;
                current.cancelled.set(true);
                button.setEnabled(false);
            });
        }
        changed.run();
        return current;
    }

    private void transfer(boolean upload, List<Uri> sources, File partial, TransferPeer peer, TransferType type) {
        if (isBusy()) return;
        int title = upload ? type.uploadTitle :
                type.archive ? R.string.linkdesk_folder_download : R.string.linkdesk_file_download;
        Job current = begin(title, true);
        current.folder = type.archive;
        new Thread(() -> {
            File stage = null;
            boolean ownsNativeTransfer = false;
            boolean uploadReady = false;
            boolean uploadComplete = false;
            try {
                // The worker owns both the cached upload and the native status across Activity recreation.
                ownsNativeTransfer = nativeTransferBusy.compareAndSet(false, true);
                if (!ownsNativeTransfer) throw new IOException("A previous transfer is still closing");
                if (upload) {
                    if (sources != null) prepareUpload(sources, partial, current, type);
                    if (!partial.isFile()) throw new IOException("No staged upload exists");
                    uploadReady = true;
                } else {
                    stage = File.createTempFile("linkdesk-transfer-", ".part", activity.getCacheDir());
                    if (!stage.delete()) throw new IOException("Could not reserve download file");
                }
                awaitDirectRoute(peer, current, title);
                File endpoint = upload ? partial : stage;
                String resumePath = upload ? partial.getParent() : partial.getAbsolutePath();
                if (current.cancelled.get() || LinkDeskDirect.startFileFor(peer.uuid, peer.invitation, upload,
                        endpoint.getAbsolutePath(), resumePath, type.archive) != 0) {
                    throw new IOException("Direct transfer unavailable");
                }
                boolean cancelSent = false;
                while (true) {
                    if (current.cancelled.get() && !cancelSent) {
                        LinkDeskDirect.nativeFileCancel(current.discardPartial);
                        cancelSent = true;
                    }
                    JSONObject update = new JSONObject(LinkDeskDirect.nativeFilePoll());
                    switch (update.optString("State")) {
                        case "complete":
                            File downloaded = upload ? null : stage;
                            uploadComplete = upload;
                            if (!upload) stage = null;
                            int message = upload ? type.uploaded : 0;
                            finish(current, message, downloaded);
                            return;
                        case "cancelled":
                            finish(current, R.string.linkdesk_file_cancelled, null);
                            return;
                        case "failed":
                            throw new IOException("Direct transfer failed");
                        case "fileProgress":
                            int percent = update.optInt("Value");
                            activity.runOnUiThread(() -> current.bar.setProgress(percent));
                            break;
                        case "fileVerifying":
                            activity.runOnUiThread(() -> {
                                current.dialog.setTitle(R.string.linkdesk_file_verifying);
                                current.dialog.getButton(AlertDialog.BUTTON_NEGATIVE).setEnabled(false);
                            });
                            break;
                    }
                    Thread.sleep(200);
                }
            } catch (IOException | JSONException | SecurityException | IllegalArgumentException error) {
                int message = current.cancelled.get() ? R.string.linkdesk_file_cancelled :
                        uploadReady ? type.uploadInterrupted :
                        !upload && partial.length() > 0 ? R.string.linkdesk_file_download_interrupted :
                                R.string.linkdesk_file_failed;
                finish(current, message, null);
            } catch (InterruptedException error) {
                Thread.currentThread().interrupt();
                finish(current, R.string.linkdesk_file_failed, null);
            } finally {
                if (stage != null) stage.delete();
                if (uploadReady && (uploadComplete || current.discardPartial)) partial.delete();
                if (ownsNativeTransfer) nativeTransferBusy.set(false);
            }
        }, "LinkDesk file transfer").start();
    }

    private void awaitDirectRoute(TransferPeer peer, Job current, int title)
            throws IOException, InterruptedException {
        long deadline = SystemClock.elapsedRealtime() + DIRECT_RECONNECT_TIMEOUT_MS;
        boolean waiting = false;
        while (!current.cancelled.get()) {
            String invitation = LinkDeskDirect.currentCode();
            if (peer.invitation.equals(LinkDeskDirect.codeFor(peer.uuid))) {
                if (waiting) activity.runOnUiThread(() -> current.dialog.setTitle(title));
                return;
            }
            if ((invitation != null && !peer.invitation.equals(invitation)) || SystemClock.elapsedRealtime() >= deadline) break;
            if (!waiting) {
                activity.runOnUiThread(() -> current.dialog.setTitle(R.string.linkdesk_direct_searching));
                waiting = true;
            }
            Thread.sleep(200);
        }
        throw new IOException("The selected direct route is unavailable");
    }

    private void prepareUpload(List<Uri> sources, File destination, Job current, TransferType type) throws IOException {
        File directory = destination.getParentFile();
        if (!directory.isDirectory() && !directory.mkdirs()) throw new IOException("Could not create upload cache");
        File temporary = File.createTempFile("linkdesk-source-", ".part", directory);
        try {
            if (type == TransferType.BATCH) {
                LinkDeskFolder.packBatch(activity.getContentResolver(), sources, temporary, current.cancelled, MAX_FILE);
            } else if (type == TransferType.FOLDER) {
                LinkDeskFolder.pack(activity.getContentResolver(), sources.get(0), temporary, current.cancelled, MAX_FILE);
            } else {
                try (InputStream input = activity.getContentResolver().openInputStream(sources.get(0));
                     OutputStream output = new FileOutputStream(temporary)) {
                    copy(input, output, current.cancelled);
                }
            }
            if (current.cancelled.get() || !temporary.renameTo(destination)) {
                throw new IOException("Could not stage the upload");
            }
        } finally {
            temporary.delete();
        }
    }

    private void save(File file, Uri uri, boolean folder) {
        Job current = begin(folder ? R.string.linkdesk_folder_saving : R.string.linkdesk_file_saving, folder);
        new Thread(() -> {
            boolean saved = false;
            try {
                if (folder) {
                    LinkDeskFolder.save(activity.getContentResolver(), file, uri, current.cancelled, MAX_FILE);
                } else {
                    try (InputStream input = new FileInputStream(file);
                         OutputStream output = activity.getContentResolver().openOutputStream(uri)) {
                        copy(input, output, current.cancelled);
                    }
                }
                saved = true;
            } catch (IOException | RuntimeException error) {
                saved = false;
            } finally {
                file.delete();
                if (!saved && !folder) {
                    try { DocumentsContract.deleteDocument(activity.getContentResolver(), uri); }
                    catch (IOException | RuntimeException ignored) { }
                }
                finish(current, saved ? (folder ? R.string.linkdesk_folder_saved : R.string.linkdesk_file_saved) :
                        current.cancelled.get() ? R.string.linkdesk_file_cancelled : R.string.linkdesk_file_failed, null);
            }
        }, "LinkDesk file save").start();
    }

    private void finish(Job current, int message, File download) {
        activity.runOnUiThread(() -> {
            if (job != current || activity.isFinishing() || activity.isDestroyed()) {
                if (download != null) download.delete();
                return;
            }
            current.dialog.dismiss();
            job = null;
            changed.run();
            if (download != null) {
                verifiedDownload = download;
                boolean picked = current.folder ? choose(Intent.ACTION_OPEN_DOCUMENT_TREE, SAVE_FOLDER) :
                        choose(Intent.ACTION_CREATE_DOCUMENT, SAVE_DOWNLOAD);
                if (!picked) {
                    verifiedDownload = null;
                    download.delete();
                }
            } else if (message != 0) {
                notify(message);
            }
        });
    }

    private void notify(int message) {
        Toast.makeText(activity, message, Toast.LENGTH_LONG).show();
    }

    private static void copy(InputStream input, OutputStream output, AtomicBoolean cancelled) throws IOException {
        if (input == null || output == null) throw new IOException("File is inaccessible");
        byte[] buffer = new byte[64 * 1024];
        long size = 0;
        int amount;
        while ((amount = input.read(buffer)) != -1) {
            size += amount;
            if (cancelled.get() || size > MAX_FILE) throw new IOException("File transfer stopped");
            output.write(buffer, 0, amount);
        }
    }

    public void destroy() {
        if (job != null) {
            job.cancelled.set(true);
            job.dialog.dismiss();
            job = null;
        }
        if (verifiedDownload != null) {
            verifiedDownload.delete();
            verifiedDownload = null;
        }
    }
}
