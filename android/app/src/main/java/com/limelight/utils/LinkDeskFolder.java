package com.limelight.utils;

import android.content.ContentResolver;
import android.database.Cursor;
import android.net.Uri;
import android.provider.DocumentsContract;
import android.provider.OpenableColumns;
import android.webkit.MimeTypeMap;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.Enumeration;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;
import java.util.zip.ZipOutputStream;

final class LinkDeskFolder {
    private static final int MAX_ENTRIES = 20_000;
    private static final int MAX_DEPTH = 64;
    private static final String DIRECTORY = DocumentsContract.Document.MIME_TYPE_DIR;
    private static final String[] ENTRY_COLUMNS = {
            DocumentsContract.Document.COLUMN_DOCUMENT_ID,
            DocumentsContract.Document.COLUMN_DISPLAY_NAME,
            DocumentsContract.Document.COLUMN_MIME_TYPE,
    };

    private LinkDeskFolder() {}

    static void pack(ContentResolver resolver, Uri tree, File archive, AtomicBoolean cancelled, long maxBytes)
            throws IOException {
        Uri source = DocumentsContract.buildDocumentUriUsingTree(tree, DocumentsContract.getTreeDocumentId(tree));
        try (Cursor root = resolver.query(source, ENTRY_COLUMNS, null, null, null);
             ZipOutputStream zip = new ZipOutputStream(new FileOutputStream(archive))) {
            if (root == null || !root.moveToFirst() || !DIRECTORY.equals(root.getString(2))) {
                throw new IOException("Cannot read the selected folder");
            }
            zip.setLevel(0);
            new FolderWriter(resolver, zip, cancelled, maxBytes).addTree(tree, root, "", 1);
        }
        if (archive.length() > maxBytes) throw new IOException("Folder exceeds the size limit");
    }

    static void packBatch(ContentResolver resolver, List<Uri> files, File archive, AtomicBoolean cancelled, long maxBytes)
            throws IOException {
        if (files.isEmpty() || files.size() >= MAX_ENTRIES) throw new IOException("Invalid selection size");
        String folder = "LinkDesk-" + UUID.randomUUID().toString().substring(0, 12);
        try (ZipOutputStream zip = new ZipOutputStream(new FileOutputStream(archive))) {
            zip.setLevel(0);
            FolderWriter writer = new FolderWriter(resolver, zip, cancelled, maxBytes);
            writer.addDirectory(folder);
            String[] nameColumn = {OpenableColumns.DISPLAY_NAME};
            for (Uri file : files) {
                checkCancelled(cancelled);
                try (Cursor metadata = resolver.query(file, nameColumn, null, null, null)) {
                    if (metadata == null || !metadata.moveToFirst() || !validName(metadata.getString(0))) {
                        throw new IOException("Cannot read the selected file name");
                    }
                    writer.addFile(file, folder + "/" + metadata.getString(0));
                }
            }
        }
        if (archive.length() > maxBytes) throw new IOException("Batch exceeds the size limit");
    }

    private static final class FolderWriter {
        private final ContentResolver resolver;
        private final ZipOutputStream zip;
        private final AtomicBoolean cancelled;
        private final byte[] buffer = new byte[64 * 1024];
        private final Set<String> paths = new HashSet<>();
        private long remaining;

        FolderWriter(ContentResolver resolver, ZipOutputStream zip, AtomicBoolean cancelled, long maxBytes) {
            this.resolver = resolver;
            this.zip = zip;
            this.cancelled = cancelled;
            remaining = maxBytes;
        }

        void addTree(Uri tree, Cursor row, String parent, int depth) throws IOException {
            checkCancelled(cancelled);
            String id = row.getString(0);
            String name = row.getString(1);
            if (id == null || !validName(name) || depth > MAX_DEPTH) {
                throw new IOException("Invalid folder entry");
            }
            String path = parent + name;
            if (DIRECTORY.equals(row.getString(2))) {
                addDirectory(path);
                Uri children = DocumentsContract.buildChildDocumentsUriUsingTree(tree, id);
                try (Cursor entries = resolver.query(children, ENTRY_COLUMNS, null, null, null)) {
                    if (entries == null) throw new IOException("Cannot read folder contents");
                    while (entries.moveToNext()) addTree(tree, entries, path + "/", depth + 1);
                }
                return;
            }
            addFile(DocumentsContract.buildDocumentUriUsingTree(tree, id), path);
        }

        private void reserve(String path) throws IOException {
            checkCancelled(cancelled);
            if (paths.size() >= MAX_ENTRIES || !paths.add(path.toLowerCase(Locale.ROOT))) {
                throw new IOException("Too many entries or a duplicate file name");
            }
        }

        void addDirectory(String path) throws IOException {
            reserve(path);
            zip.putNextEntry(new ZipEntry(path + "/"));
            zip.closeEntry();
        }

        void addFile(Uri file, String path) throws IOException {
            reserve(path);
            try (InputStream input = resolver.openInputStream(file)) {
                if (input == null) throw new IOException("Cannot open folder entry");
                zip.putNextEntry(new ZipEntry(path));
                int read;
                while ((read = input.read(buffer)) != -1) {
                    checkCancelled(cancelled);
                    if (read > remaining) throw new IOException("Folder exceeds the size limit");
                    zip.write(buffer, 0, read);
                    remaining -= read;
                }
                zip.closeEntry();
            }
        }
    }

    private static boolean validName(String name) {
        if (name == null || name.isEmpty() || name.endsWith(".") || name.endsWith(" ")) return false;
        for (int i = 0; i < name.length(); i++) {
            char character = name.charAt(i);
            if (character < 32 || "\\/:<>\"|?*".indexOf(character) >= 0) return false;
        }
        return true;
    }

    static void save(ContentResolver resolver, File archive, Uri tree, AtomicBoolean cancelled, long maxBytes)
            throws IOException {
        Uri destination = DocumentsContract.buildDocumentUriUsingTree(tree, DocumentsContract.getTreeDocumentId(tree));
        Uri root = null;
        boolean complete = false;
        try (ZipFile zip = new ZipFile(archive)) {
            if (zip.size() == 0 || zip.size() > MAX_ENTRIES) throw new IOException("Invalid folder size");
            Set<String> paths = new HashSet<>();
            Map<String, Uri> directories = new HashMap<>();
            byte[] buffer = new byte[64 * 1024];
            long remaining = maxBytes;
            Enumeration<? extends ZipEntry> entries = zip.entries();
            while (entries.hasMoreElements()) {
                checkCancelled(cancelled);
                ZipEntry entry = entries.nextElement();
                String name = entry.getName();
                String path = entry.isDirectory() ? name.substring(0, name.length() - 1) : name;
                validatePath(path);
                if (!paths.add(path)) throw new IOException("Duplicate folder entry");

                int slash = path.lastIndexOf('/');
                if (root == null) {
                    if (slash != -1 || !entry.isDirectory() || entry.getSize() != 0) {
                        throw new IOException("Expected a single folder root");
                    }
                    root = create(resolver, destination, DIRECTORY, path);
                    directories.put(path, root);
                    continue;
                }
                Uri parent = slash == -1 ? null : directories.get(path.substring(0, slash));
                if (parent == null) throw new IOException("Missing parent in the folder");
                String leaf = path.substring(slash + 1);
                long size = entry.getSize();
                if (entry.isDirectory()) {
                    if (size != 0) throw new IOException("Invalid directory entry");
                    directories.put(path, create(resolver, parent, DIRECTORY, leaf));
                } else {
                    if (size < 0 || size > remaining) throw new IOException("Folder exceeds the size limit");
                    Uri file = create(resolver, parent, mimeType(leaf), leaf);
                    copy(zip, entry, resolver, file, buffer, cancelled);
                    remaining -= size;
                }
            }
            checkCancelled(cancelled);
            complete = true;
        } finally {
            if (!complete && root != null) {
                try { DocumentsContract.deleteDocument(resolver, root); }
                catch (IOException | RuntimeException ignored) {}
            }
        }
    }

    private static void validatePath(String path) throws IOException {
        String[] segments = path.split("/", -1);
        if (segments.length > MAX_DEPTH || path.indexOf('\\') >= 0 || path.indexOf(':') >= 0 ||
                path.indexOf(0) >= 0) {
            throw new IOException("Invalid folder path");
        }
        for (String segment : segments) {
            if (segment.isEmpty() || segment.equals(".") || segment.equals("..")) {
                throw new IOException("Invalid folder path");
            }
        }
    }

    private static Uri create(ContentResolver resolver, Uri parent, String mimeType, String name) throws IOException {
        Uri document = DocumentsContract.createDocument(resolver, parent, mimeType, name);
        if (document == null) throw new IOException("Cannot create document");
        return document;
    }

    private static String mimeType(String name) {
        int dot = name.lastIndexOf('.');
        String known = dot < 0 ? null : MimeTypeMap.getSingleton().getMimeTypeFromExtension(
                name.substring(dot + 1).toLowerCase(Locale.ROOT));
        return known == null ? "application/octet-stream" : known;
    }

    private static void copy(ZipFile zip, ZipEntry entry, ContentResolver resolver, Uri file, byte[] buffer,
            AtomicBoolean cancelled) throws IOException {
        long remaining = entry.getSize();
        try (InputStream input = zip.getInputStream(entry); OutputStream output = resolver.openOutputStream(file)) {
            if (input == null || output == null) throw new IOException("Cannot open document");
            int read;
            while ((read = input.read(buffer)) != -1) {
                checkCancelled(cancelled);
                if (read > remaining) throw new IOException("Folder entry exceeds its declared size");
                output.write(buffer, 0, read);
                remaining -= read;
            }
        }
        if (remaining != 0) throw new IOException("Incomplete folder entry");
    }

    private static void checkCancelled(AtomicBoolean cancelled) throws IOException {
        if (cancelled.get()) throw new IOException("Folder save cancelled");
    }
}
