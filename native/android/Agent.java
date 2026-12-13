package dev.ninelives.agent;

import android.accessibilityservice.AccessibilityServiceInfo;
import android.app.Instrumentation;
import android.app.UiAutomation;
import android.net.LocalSocket;
import android.net.LocalSocketAddress;
import android.os.Bundle;
import android.system.Os;
import android.system.OsConstants;
import android.system.StructPollfd;
import android.util.JsonReader;
import android.util.JsonToken;
import android.util.JsonWriter;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.accessibility.AccessibilityWindowInfo;
import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStreamWriter;
import java.io.StringReader;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;

// Self-instrumentation keeps the agent alive independently of the app under test.
// One owned emulator, one connection, no reconnect or repeated input.
public final class Agent extends Instrumentation {
    private static final String VERSION = "9l.device/1";
    private static final int LIMIT = 32768;
    private static final class Failure extends Exception {
        Failure(String code) { super(code); }
    }

    private String session, target, socketName;
    private UiAutomation ui;
    private final StructPollfd peer = new StructPollfd();
    private long deadline;

    @Override public void onCreate(Bundle args) {
        super.onCreate(args);
        session = args.getString("session");
        target = args.getString("target");
        socketName = args.getString("socket");
        start();
    }

    @Override public void onStart() {
        int status = 0;
        try (LocalSocket socket = new LocalSocket()) {
            if (!session.matches("[a-f0-9-]{36}") || !socketName.matches("9l-[a-f0-9-]{36}") ||
                    !target.matches("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z0-9_]+)+") || target.length() > 200) return;
            ui = getUiAutomation();
            AccessibilityServiceInfo info = ui.getServiceInfo();
            info.flags |= AccessibilityServiceInfo.FLAG_REPORT_VIEW_IDS | AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS;
            ui.setServiceInfo(info);
            socket.connect(new LocalSocketAddress(socketName, LocalSocketAddress.Namespace.ABSTRACT));
            peer.fd = socket.getFileDescriptor();
            peer.events = (short) OsConstants.POLLIN;
            serve(socket);
            status = -1;
        } catch (Exception ignored) {
            // No framework exceptions, text or tree content in instrumentation output.
        } finally {
            finish(status, new Bundle());
        }
    }

    private void serve(LocalSocket socket) throws Exception {
        InputStream input = socket.getInputStream();
        byte[] line = new byte[LIMIT];
        byte[] chunk = new byte[4096];
        int used = 0, sequence = 0;
        for (;;) {
            int read = input.read(chunk);
            if (read < 0) return;
            if (used + read > LIMIT) throw new Failure("invalid");
            for (int i = 0; i < read; i++) {
                if (chunk[i] == 10 && i != read - 1) throw new Failure("invalid");
                line[used++] = chunk[i];
            }
            if (line[used - 1] != 10) continue;
            String json = StandardCharsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(line, 0, used)).toString();
            used = 0;
            List<String> frame = new ArrayList<>();
            try (JsonReader reader = new JsonReader(new StringReader(json))) {
                reader.beginArray();
                while (reader.hasNext()) {
                    if (frame.size() >= 6 || reader.peek() != JsonToken.STRING) throw new Failure("invalid");
                    frame.add(reader.nextString());
                }
                reader.endArray();
                if (reader.peek() != JsonToken.END_DOCUMENT) throw new Failure("invalid");
            }
            if (frame.size() < 4 || !VERSION.equals(frame.get(0)) || !Integer.toString(++sequence).equals(frame.get(1)) ||
                    (sequence == 1) != frame.get(2).equals("hello")) throw new Failure("invalid");
            deadline = Long.parseLong(frame.get(3));
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            try (JsonWriter writer = new JsonWriter(new OutputStreamWriter(out, StandardCharsets.UTF_8))) {
                writer.beginArray().value(VERSION).value(frame.get(1)).value(frame.get(2));
                try {
                    check();
                    String[] result = perform(frame.get(2), frame.subList(4, frame.size()));
                    writer.value("ok");
                    for (String value : result) writer.value(value);
                } catch (Failure e) {
                    writer.value("error").value(e.getMessage());
                }
                writer.endArray();
            }
            out.write(10);
            if (out.size() > LIMIT) throw new Failure("invalid");
            out.writeTo(socket.getOutputStream());
        }
    }

    private void check() throws Exception {
        if (System.currentTimeMillis() >= deadline) throw new Failure("expired");
        if (Os.poll(new StructPollfd[]{peer}, 0) != 0) throw new Failure("invalid");
    }

    private boolean owned(AccessibilityNodeInfo node) {
        return node != null && target.contentEquals(node.getPackageName() == null ? "" : node.getPackageName());
    }

    private static String[] bool(boolean b) { return new String[]{Boolean.toString(b)}; }

    // A window update can invalidate a child between getChildCount and
    // getChild. Discard the partial walk and read the same window once
    // from a fresh root. Both walks share one node limit and deadline.
    private boolean snapshot(AccessibilityNodeInfo root) throws Exception {
        int remaining = 2048;
        int window = root.getWindowId();
        walk: for (int attempt = 0; attempt < 2; attempt++) {
            if (attempt != 0) {
                check();
                if (!ui.clearCache()) return false;
                root = ui.getRootInActiveWindow();
                if (!owned(root) || root.getWindowId() != window) return false;
            }
            ArrayDeque<AccessibilityNodeInfo> queue = new ArrayDeque<>();
            if (--remaining < 0) return false;
            queue.add(root);
            while (!queue.isEmpty()) {
                check();
                AccessibilityNodeInfo node = queue.remove();
                int count = node.getChildCount();
                if (count > remaining) return false;
                remaining -= count;
                for (int i = 0; i < count; i++) {
                    AccessibilityNodeInfo child = node.getChild(i);
                    if (child == null) continue walk;
                    queue.add(child);
                }
            }
            return true;
        }
        return false;
    }

    private String[] perform(String op, List<String> args) throws Exception {
        if (args.isEmpty() && op.equals("hello")) return new String[]{session, target};
        if (args.isEmpty() && op.equals("clock")) return new String[]{Long.toString(System.currentTimeMillis())};
        if (args.isEmpty() && op.equals("ping")) return new String[0];
        if (!ui.clearCache()) throw new Failure("changed");
        AccessibilityNodeInfo root = ui.getRootInActiveWindow();
        if (!owned(root)) throw new Failure("missing");
        if (args.isEmpty() && op.equals("keyboard")) {
            for (AccessibilityWindowInfo window : ui.getWindows())
                if (window.getType() == AccessibilityWindowInfo.TYPE_INPUT_METHOD) return bool(true);
            return bool(false);
        }
        if (args.isEmpty() && op.equals("snapshot")) return bool(snapshot(root));
        if (args.size() != (op.equals("fill") ? 2 : 1) || !args.get(0).matches("[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}"))
            throw new Failure("invalid");
        String id = args.get(0);
        if (op.equals("label")) {
            for (AccessibilityNodeInfo n : root.findAccessibilityNodeInfosByText(id)) {
                if (owned(n) && !n.isPassword() && ((n.getText() != null && id.contentEquals(n.getText())) ||
                        (n.getContentDescription() != null && id.contentEquals(n.getContentDescription())))) return bool(true);
            }
            return bool(false);
        }
        String resource = target + ":id/" + id;
        List<AccessibilityNodeInfo> matches = root.findAccessibilityNodeInfosByViewId(resource);
        for (AccessibilityNodeInfo match : matches)
            if (!owned(match) || !resource.equals(match.getViewIdResourceName())) throw new Failure("changed");
        if (op.equals("count")) return new String[]{Integer.toString(Math.min(2, matches.size()))};
        if (matches.size() != 1) throw new Failure(matches.isEmpty() ? "missing" : "ambiguous");
        AccessibilityNodeInfo node = matches.get(0);
        switch (op) {
            case "visible": return bool(node.isVisibleToUser());
            case "enabled": return bool(node.isEnabled());
            case "checked":
                if (!node.isCheckable()) throw new Failure("unsupported");
                return bool(node.isChecked());
            case "text":
                if (node.isPassword()) throw new Failure("unsupported");
                if (node.isEditable() && (node.isShowingHintText() || node.getText() == null)) return new String[]{""};
                if (node.getText() == null || node.getText().length() > 4096) throw new Failure("unsupported");
                String text = node.getText().toString();
                if (text.getBytes(StandardCharsets.UTF_8).length > 4096) throw new Failure("unsupported");
                return new String[]{text};
            case "tap":
                if (!node.isVisibleToUser() || !node.isEnabled() || !node.isClickable()) throw new Failure("notHittable");
                check();
                if (!node.performAction(AccessibilityNodeInfo.ACTION_CLICK)) throw new Failure("changed");
                return new String[0];
            case "fill":
                String value = args.get(1);
                if (!node.isEditable() || node.isPassword() || value.getBytes(StandardCharsets.UTF_8).length > 4096 ||
                        value.matches("(?s).*\\p{Cc}.*")) throw new Failure("unsupported");
                if (!node.isVisibleToUser() || !node.isEnabled()) throw new Failure("notHittable");
                // Focus may run validation or replace the control. Never retarget the write.
                check();
                if (!node.isFocused() && !node.performAction(AccessibilityNodeInfo.ACTION_FOCUS))
                    throw new Failure("changed");
                check();
                if (!ui.clearCache() || !node.refresh() || !owned(node) || !resource.equals(node.getViewIdResourceName()) ||
                        !node.isFocused() || !node.isVisibleToUser() || !node.isEnabled() || !node.isEditable() || node.isPassword())
                    throw new Failure("changed");
                root = ui.getRootInActiveWindow();
                if (!owned(root)) throw new Failure("changed");
                matches = root.findAccessibilityNodeInfosByViewId(resource);
                if (matches.size() != 1 || !node.equals(matches.get(0))) throw new Failure("changed");
                Bundle input = new Bundle();
                input.putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, value);
                check();
                if (!node.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, input) ||
                        !node.refresh() || !owned(node) || node.isPassword() || !resource.equals(node.getViewIdResourceName()) ||
                        !value.contentEquals(node.getText() == null || node.isShowingHintText() ? "" : node.getText()))
                    throw new Failure("changed");
                return new String[0];
            default: throw new Failure("invalid");
        }
    }
}
