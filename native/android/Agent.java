package dev.ninelives.agent;

import android.accessibilityservice.AccessibilityServiceInfo;
import android.app.Instrumentation;
import android.app.UiAutomation;
import android.content.Intent;
import android.graphics.Rect;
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
    static final class Failure extends Exception {
        Failure(String code) { super(code); }
    }

    private String session, target, socketName, activity;
    private UiAutomation ui;
    private final StructPollfd peer = new StructPollfd();
    private long deadline;

    @Override public void onCreate(Bundle args) {
        super.onCreate(args);
        session = args.getString("session");
        target = args.getString("target");
        socketName = args.getString("socket");
        activity = args.getString("activity");
        start();
    }

    // The host socket is an agent listener in the engine's private native
    // socket directory. Never resolve a relative component supplied by adb.
    static boolean simulatorSocket(String name) {
        return name.length() <= 102 && !name.contains("/../") && !name.contains("/./") &&
                name.matches("/(?:[A-Za-z0-9_.-]+/)*9l-g[cs]-[0-9]+/r-[a-f0-9]{16}/d/agent-[a-f0-9]{8}");
    }

    @Override public void onStart() {
        int status = 0;
        try (LocalSocket socket = new LocalSocket()) {
            // Only a copy repackaged for a host-process simulator instruments
            // the app itself. It names a host socket and starts the activity.
            boolean inApp = activity != null;
            if (!session.matches("[a-f0-9-]{36}") || !(inApp ? simulatorSocket(socketName) : socketName.matches("9l-[a-f0-9-]{36}")) ||
                    !target.matches("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z0-9_]+)+") || target.length() > 200) return;
            if (inApp && (!activity.matches("[A-Za-z0-9_.]{1,200}") || !target.equals(getTargetContext().getPackageName()))) return;
            ui = getUiAutomation();
            AccessibilityServiceInfo info = ui.getServiceInfo();
            info.flags |= AccessibilityServiceInfo.FLAG_REPORT_VIEW_IDS | AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS;
            ui.setServiceInfo(info);
            socket.connect(new LocalSocketAddress(socketName, inApp ? LocalSocketAddress.Namespace.FILESYSTEM : LocalSocketAddress.Namespace.ABSTRACT));
            peer.fd = socket.getFileDescriptor();
            peer.events = (short) OsConstants.POLLIN;
            if (inApp) getTargetContext().startActivity(new Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
                    .setClassName(target, activity.startsWith(".") ? target + activity : activity).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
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
                    if (frame.get(2).equals("elements")) {
                        int bytes = 128;
                        for (String part : result) bytes += 3 + org.json.JSONObject.quote(part).getBytes(StandardCharsets.UTF_8).length;
                        if (bytes >= LIMIT) throw new Failure("unsupported");
                    }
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

    // A View reports "<package>:id/<name>" and the framework resolves that
    // name itself. Flutter's bridge reports Semantics(identifier:) as the bare
    // name on a virtual node, which that lookup never finds: when it finds
    // nothing, the window is walked for the bare name. A partial walk
    // establishes neither absence nor uniqueness.
    private List<AccessibilityNodeInfo> named(AccessibilityNodeInfo root, String resource, String id) throws Exception {
        List<AccessibilityNodeInfo> matches = new ArrayList<>(root.findAccessibilityNodeInfosByViewId(resource));
        for (AccessibilityNodeInfo match : matches)
            if (!owned(match) || !resource.equals(match.getViewIdResourceName())) throw new Failure("changed");
        if (!matches.isEmpty()) return matches;
        return walk(root, id, Match.ID);
    }

    private enum Match { ID, BUTTON, TEXT, CONTAINS, PREFIX, FIELD, ALL }

    private static boolean matches(AccessibilityNodeInfo node, String label, Match mode) {
        if (mode == Match.ALL) return true;
        if (mode == Match.FIELD) return node.isEditable() && node.isVisibleToUser();
        if (mode == Match.ID) return label.equals(node.getViewIdResourceName());
        if (node.isPassword() || node.isEditable()) return false;
        if (mode == Match.BUTTON && !"android.widget.Button".contentEquals(
                node.getClassName() == null ? "" : node.getClassName())) return false;
        CharSequence description = node.getContentDescription();
        CharSequence name = description == null || description.length() == 0 ? node.getText() : description;
        return name != null && (mode == Match.CONTAINS ? name.toString().contains(label) :
                mode == Match.PREFIX ? name.toString().startsWith(label) : label.contentEquals(name));
    }

    private List<AccessibilityNodeInfo> walk(AccessibilityNodeInfo root, String value, Match mode) throws Exception {
        List<AccessibilityNodeInfo> matches = new ArrayList<>();
        ArrayDeque<AccessibilityNodeInfo> queue = new ArrayDeque<>();
        queue.add(root);
        int remaining = 4095;
        while (!queue.isEmpty()) {
            check();
            AccessibilityNodeInfo node = queue.remove();
            if (mode == Match.ALL && (!owned(node) || node.isEditable() || node.isPassword())) continue;
            if (owned(node) && matches(node, value, mode)) matches.add(node);
            int count = node.getChildCount();
            // A walk that stops early cannot say the control is absent.
            if (count > remaining) throw new Failure("unsupported");
            remaining -= count;
            for (int i = 0; i < count; i++) {
                AccessibilityNodeInfo child = node.getChild(i);
                if (child == null) throw new Failure("changed");
                queue.add(child);
            }
        }
        return matches;
    }

    private static final int CLICK = 0, EDIT = 1, CHECK = 2;

    private static boolean takes(AccessibilityNodeInfo node, int action) {
        return action == EDIT ? node.isEditable() : action == CHECK ? node.isCheckable() : node.isClickable();
    }

    // Flutter gives Semantics(identifier:) a node of its own when the widget
    // below it has one: the click, the text or the check then belongs to a
    // descendant. Only a bare name is followed down, and only to the one
    // descendant that takes the action; two would be a guess.
    private AccessibilityNodeInfo acting(AccessibilityNodeInfo node, boolean bare, int action) throws Exception {
        if (takes(node, action) || !bare) return takes(node, action) ? node : null;
        AccessibilityNodeInfo found = null;
        ArrayDeque<AccessibilityNodeInfo> queue = new ArrayDeque<>();
        queue.add(node);
        int remaining = 512;
        while (!queue.isEmpty()) {
            check();
            AccessibilityNodeInfo next = queue.remove();
            if (next != node && owned(next) && takes(next, action)) {
                if (found != null) throw new Failure("ambiguous");
                found = next;
            }
            int count = next.getChildCount();
            if (count > remaining) throw new Failure("unsupported");
            remaining -= count;
            for (int i = 0; i < count; i++) {
                AccessibilityNodeInfo child = next.getChild(i);
                if (child == null) throw new Failure("changed");
                queue.add(child);
            }
        }
        return found;
    }

    // A window can change between the SDK's count and the action, or
    // halfway through a bare-ID walk. Only the read belongs in this loop.
    // A refused click is "clickRefused", never retryable.
    static abstract class Readiness<T> {
        abstract T read() throws Exception;
        long now() { return android.os.SystemClock.elapsedRealtime(); }
        void pause(long ms) throws Exception { Thread.sleep(ms); }

        final T resolve() throws Exception {
            long end = now() + 2000;
            for (int attempt = 0; ; attempt++) {
                // A sleep can overrun and a successful Binder read can itself
                // consume the remaining budget. Neither may authorize input.
                if (now() >= end) throw new Failure("expired");
                T result;
                try {
                    result = read();
                } catch (Failure e) {
                    String code = e.getMessage();
                    if (!"changed".equals(code) && !"missing".equals(code) && !"notHittable".equals(code) && !"focusLost".equals(code)) throw e;
                    if (attempt >= 19 || end - now() <= 100) throw e;
                    pause(100);
                    continue;
                }
                if (now() >= end) throw new Failure("expired");
                return result;
            }
        }
    }

    private abstract class ControlRead extends Readiness<AccessibilityNodeInfo> {
        final int window;
        ControlRead(int window) { this.window = window; }

        @Override void pause(long ms) throws Exception {
            check();
            if (deadline - System.currentTimeMillis() <= ms) throw new Failure("expired");
            super.pause(ms);
        }

        AccessibilityNodeInfo freshRoot() throws Exception {
            check();
            if (!ui.clearCache()) throw new Failure("changed");
            AccessibilityNodeInfo root = ui.getRootInActiveWindow();
            if (root == null) throw new Failure("missing");
            if (!owned(root) || root.getWindowId() != window) throw new Failure("windowChanged");
            return root;
        }
    }

    private AccessibilityNodeInfo readyButton(AccessibilityNodeInfo initial, String resource, String id, boolean conditional) throws Exception {
        return new ControlRead(initial.getWindowId()) {
            boolean first = true;
            String resolvedName;
            @Override AccessibilityNodeInfo read() throws Exception {
                check();
                AccessibilityNodeInfo root = first ? initial : freshRoot();
                first = false;
                List<AccessibilityNodeInfo> matches = named(root, resource, id);
                if (matches.size() != 1) throw new Failure(matches.isEmpty() ? "missing" : "ambiguous");
                AccessibilityNodeInfo node = matches.get(0);
                String name = node.getViewIdResourceName();
                if (resolvedName != null && !resolvedName.equals(name)) throw new Failure("unsupported");
                resolvedName = name;
                AccessibilityNodeInfo button = acting(node, id.equals(name), CLICK);
                if (button == null || !node.isVisibleToUser() || !node.isEnabled() ||
                        !button.isVisibleToUser() || !button.isEnabled()) throw new Failure("notHittable");
                if (conditional && button != node) throw new Failure("unsupported");
                return button;
            }
        }.resolve();
    }

    // A label has no identifier to look up again, so every look walks the
    // window. Same rules as readyButton: one window, one match, no input here.
    private AccessibilityNodeInfo readyLabel(AccessibilityNodeInfo initial, String label, Match mode) throws Exception {
        return new ControlRead(initial.getWindowId()) {
            boolean first = true;
            @Override AccessibilityNodeInfo read() throws Exception {
                check();
                AccessibilityNodeInfo root = first ? initial : freshRoot();
                first = false;
                List<AccessibilityNodeInfo> found = walk(root, label, mode);
                if (found.size() != 1) throw new Failure(found.isEmpty() ? "missing" : "ambiguous");
                AccessibilityNodeInfo item = found.get(0);
                if (!item.isClickable() || !item.isEnabled() || !item.isVisibleToUser()) throw new Failure("notHittable");
                return item;
            }
        }.resolve();
    }

    // A field that cannot take focus is not actionable, before or after focus
    // was requested. Only one that still can take it has merely lost it.
    static void checkFocus(boolean required, boolean focused, boolean focusable) throws Failure {
        if (focused) return;
        if (!focusable) throw new Failure("notHittable");
        if (required) throw new Failure("focusLost");
    }

    // A native field may appear before its window accepts focus. Check
    // again after focusing, when the IME may have changed the active tree.
    // Always bind the write to the original, still-unique resource node.
    private AccessibilityNodeInfo readyField(AccessibilityNodeInfo original, String resource, boolean requireFocus) throws Exception {
        return new ControlRead(original.getWindowId()) {
            @Override AccessibilityNodeInfo read() throws Exception {
                AccessibilityNodeInfo root = freshRoot();
                List<AccessibilityNodeInfo> matches = root.findAccessibilityNodeInfosByViewId(resource);
                if (matches.size() != 1) throw new Failure(matches.isEmpty() ? "missing" : "ambiguous");
                AccessibilityNodeInfo field = matches.get(0);
                if (!owned(field) || !resource.equals(field.getViewIdResourceName()) || !field.equals(original) ||
                        !field.isEditable() || field.isPassword() != original.isPassword()) throw new Failure("fieldReplaced");
                AccessibilityWindowInfo active = field.getWindow();
                if (active == null || !active.isFocused() || !active.isActive() ||
                        !field.isVisibleToUser() || !field.isEnabled()) throw new Failure("notHittable");
                checkFocus(requireFocus, field.isFocused(), field.isFocusable());
                return field;
            }
        }.resolve();
    }

    static abstract class Observation {
        abstract boolean matches() throws Exception;
        void sleep(long ms) throws InterruptedException { Thread.sleep(ms); }
    }

    // Flutter can echo a value before the input method overwrites it.
    // Once matched, read exactly once more. Never retry a lost value or a write.
    static boolean textPersists(boolean flutter, Observation read) throws Exception {
        if (!flutter) return read.matches();
        for (int i = 0; i <= 20; i++) {
            if (read.matches()) {
                read.sleep(500);
                return read.matches();
            }
            if (i < 20) read.sleep(100);
        }
        return false;
    }

    // What a field shows. A password field shows its mask: only the length is comparable.
    private static boolean shows(AccessibilityNodeInfo field, String value) {
        CharSequence shown = field.getText() == null || field.isShowingHintText() ? "" : field.getText();
        return field.isPassword() ? shown.length() == value.length() : value.contentEquals(shown);
    }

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

    private boolean keyboardVisible() {
        for (AccessibilityWindowInfo window : ui.getWindows())
            if (window.getType() == AccessibilityWindowInfo.TYPE_INPUT_METHOD) return true;
        return false;
    }

    // A flat, bounded projection of visible app nodes. Never return field content.
    private String[] elements(AccessibilityNodeInfo root) throws Exception {
        List<String> values = new ArrayList<>();
        Rect rect = new Rect();
        for (AccessibilityNodeInfo node : walk(root, "", Match.ALL)) {
            if (!node.isVisibleToUser() || node.isEditable() || node.isPassword()) continue;
            node.getBoundsInScreen(rect);
            if (rect.isEmpty()) continue;
            CharSequence desc = node.getContentDescription();
            if (desc == null || desc.length() == 0) desc = node.getText();
            String label = desc == null ? "" : desc.toString();
            String id = node.getViewIdResourceName();
            if (values.size() >= 2560 || label.getBytes(StandardCharsets.UTF_8).length > 4096 ||
                    (id != null && id.getBytes(StandardCharsets.UTF_8).length > 256)) throw new Failure("unsupported");
            values.add(String.valueOf(node.getClassName()));
            values.add(id == null ? "" : id);
            values.add(label);
            values.add(Integer.toString(rect.left));
            values.add(Integer.toString(rect.top));
            values.add(Integer.toString(rect.width()));
            values.add(Integer.toString(rect.height()));
            values.add(Boolean.toString(node.isEnabled()));
            values.add(Boolean.toString(node.isScrollable()));
            values.add(Boolean.toString(node.isClickable()));
        }
        return values.toArray(new String[0]);
    }

    private static boolean inPackage(AccessibilityNodeInfo node, String pkg) {
        return node != null && node.getPackageName() != null && pkg.contentEquals(node.getPackageName());
    }

    // RemoteViews may belong to the sender. Only a framework title inside
    // a System UI notification row can select that row.
    private AccessibilityNodeInfo notificationRow(AccessibilityNodeInfo title, int windowId) throws Exception {
        AccessibilityNodeInfo parent = title;
        for (int i = 0; i < 12; i++) {
            check();
            parent = parent.getParent();
            if (parent == null) return null;
            if (parent.getWindowId() != windowId) throw new Failure("changed");
            if ("com.android.systemui:id/expandableNotificationRow".equals(parent.getViewIdResourceName()))
                return inPackage(parent, "com.android.systemui") && parent.isVisibleToUser() ? parent : null;
        }
        return null;
    }

    private String[] notification(String title, boolean tap) throws Exception {
        if (title.trim().isEmpty() || title.length() > 64 || title.matches("(?s).*\\p{Cc}.*")) throw new Failure("invalid");
        String pkg = "com.android.systemui";
        AccessibilityNodeInfo row = null;
        AccessibilityNodeInfo shade = ui.getRootInActiveWindow();
        if (inPackage(shade, pkg)) {
            ArrayDeque<AccessibilityNodeInfo> queue = new ArrayDeque<>();
            queue.add(shade);
            int remaining = 4095;
            while (!queue.isEmpty()) {
                check();
                AccessibilityNodeInfo item = queue.remove();
                if (item.getWindowId() != shade.getWindowId()) throw new Failure("changed");
                if ("android:id/title".equals(item.getViewIdResourceName())
                        && !item.isPassword() && !item.isEditable() && item.isVisibleToUser()
                        && item.getText() != null && title.contentEquals(item.getText())) {
                    AccessibilityNodeInfo candidate = notificationRow(item, shade.getWindowId());
                    if (candidate != null) {
                        if (row != null && !row.equals(candidate)) throw new Failure("ambiguous");
                        row = candidate;
                    }
                }
                int children = item.getChildCount();
                if (children > remaining) throw new Failure("unsupported");
                remaining -= children;
                for (int i = 0; i < children; i++) {
                    AccessibilityNodeInfo child = item.getChild(i);
                    if (child == null) throw new Failure("changed");
                    queue.add(child);
                }
            }
        }
        if (!tap) return bool(row != null);
        if (row == null) throw new Failure("missing");
        if (!row.isClickable() || !row.isVisibleToUser() || !row.isEnabled()) throw new Failure("notHittable");
        check();
        if (!row.performAction(AccessibilityNodeInfo.ACTION_CLICK)) throw new Failure("clickRefused");
        return new String[0];
    }

    private String[] allowNotifications(AccessibilityNodeInfo root) throws Exception {
        String pkg = "com.android.permissioncontroller";
        if (!inPackage(root, pkg)) {
            pkg = "com.google.android.permissioncontroller";
            if (!inPackage(root, pkg)) return bool(false);
        }
        // Google images may use the AOSP resource namespace. Verify both the
        // request and its exact positive button in the permission controller.
        boolean notification = false;
        for (AccessibilityNodeInfo message : root.findAccessibilityNodeInfosByText("notifications")) {
            if (inPackage(message, pkg) && message.isVisibleToUser() && message.getText() != null &&
                    message.getText().toString().contains("send you notifications")) notification = true;
        }
        if (!notification) return bool(false);
        List<AccessibilityNodeInfo> buttons = root.findAccessibilityNodeInfosByViewId("com.android.permissioncontroller:id/permission_allow_button");
        if (buttons.isEmpty() && pkg.startsWith("com.google."))
            buttons = root.findAccessibilityNodeInfosByViewId(pkg + ":id/permission_allow_button");
        if (buttons.size() != 1) return bool(false);
        AccessibilityNodeInfo button = buttons.get(0);
        if (!inPackage(button, pkg) || !button.isVisibleToUser() || !button.isEnabled()) return bool(false);
        check();
        if (!button.performAction(AccessibilityNodeInfo.ACTION_CLICK)) throw new Failure("clickRefused");
        return bool(true);
    }

    private String[] browserLink(AccessibilityNodeInfo root, String pkg) throws Exception {
        if (pkg.length() > 200 || !pkg.matches("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z0-9_]+)+")) throw new Failure("invalid");
        if (!inPackage(root, pkg)) throw new Failure("missing");
        String link = null;
        for (AccessibilityNodeInfo item : root.findAccessibilityNodeInfosByText("http")) {
            if (!inPackage(item, pkg) || !item.isVisibleToUser() || item.isPassword() || item.isEditable() ||
                    item.getText() == null || !"android.widget.TextView".contentEquals(String.valueOf(item.getClassName()))) continue;
            String value = item.getText().toString();
            if (!value.matches("https?://\\S+")) continue;
            if (value.getBytes(StandardCharsets.UTF_8).length > 4096) throw new Failure("unsupported");
            if (link != null) throw new Failure("ambiguous");
            link = value;
        }
        return link == null ? new String[0] : new String[]{link};
    }

    // Two flags in order: enabled, checked. A star leaves a flag unconstrained.
    // Always check the action node itself, never a different descendant.
    static boolean matchesFlags(String flags, boolean enabled, boolean checkable, boolean checked) throws Failure {
        if (!flags.matches("[01*][01*]") || flags.equals("**")) throw new Failure("invalid");
        if (flags.charAt(1) != '*' && !checkable) throw new Failure("unsupported");
        return (flags.charAt(0) == '*' || (flags.charAt(0) == '1') == enabled) &&
                (flags.charAt(1) == '*' || (flags.charAt(1) == '1') == checked);
    }

    private boolean matchesState(AccessibilityNodeInfo node, String flags) throws Failure {
        return matchesFlags(flags, node.isEnabled(), node.isCheckable(), node.isChecked()) && node.isVisibleToUser();
    }

    private String[] perform(String op, List<String> args) throws Exception {
        if (args.isEmpty() && op.equals("hello")) return new String[]{session, target};
        if (args.isEmpty() && op.equals("clock")) return new String[]{Long.toString(System.currentTimeMillis())};
        if (args.isEmpty() && op.equals("ping")) return new String[0];
        if (!ui.clearCache()) throw new Failure("changed");
        AccessibilityNodeInfo root = ui.getRootInActiveWindow();
        if (args.isEmpty() && op.equals("allow-notifications")) return allowNotifications(root);
        if (args.size() == 1 && (op.equals("notification-visible") || op.equals("notification-tap")))
            return notification(args.get(0), op.equals("notification-tap"));
        if (args.size() == 1 && op.equals("browser-link")) return browserLink(root, args.get(0));
        if (!owned(root)) throw new Failure("missing");
        if (args.isEmpty() && op.equals("keyboard")) return bool(keyboardVisible());
        if (args.isEmpty() && op.equals("snapshot")) return bool(snapshot(root));
        if (args.isEmpty() && op.equals("elements")) return elements(root);
        boolean conditional = op.endsWith("matches-state") || op.endsWith("tap-when");
        if (op.startsWith("button-") || op.startsWith("text-") || op.startsWith("contains-") || op.startsWith("prefix-")) {
            if (args.size() != (conditional ? 2 : 1) || args.get(0).trim().isEmpty() || args.get(0).getBytes(StandardCharsets.UTF_8).length > 256 ||
                    args.get(0).replace("\n", "").matches("(?s).*\\p{Cc}.*")) throw new Failure("invalid");
            Match mode = op.startsWith("button-") ? Match.BUTTON : op.startsWith("text-") ? Match.TEXT :
                    op.startsWith("prefix-") ? Match.PREFIX : Match.CONTAINS;
            String action = op.substring(op.indexOf('-') + 1);
            if ((mode == Match.CONTAINS || mode == Match.PREFIX) && !action.equals("count") && !action.equals("visible")) throw new Failure("invalid");
            if (action.equals("tap") || action.equals("tap-when")) {
                AccessibilityNodeInfo item = readyLabel(root, args.get(0), mode);
                if (conditional && !matchesState(item, args.get(1))) throw new Failure("changed");
                check();
                if (!item.performAction(AccessibilityNodeInfo.ACTION_CLICK)) throw new Failure("clickRefused");
                return new String[0];
            }
            List<AccessibilityNodeInfo> found = walk(root, args.get(0), mode);
            if (action.equals("count")) return new String[]{Integer.toString(Math.min(2, found.size()))};
            if (action.equals("visible") && found.isEmpty()) return bool(false);
            if (found.size() != 1) throw new Failure(found.isEmpty() ? "missing" : "ambiguous");
            AccessibilityNodeInfo item = found.get(0);
            switch (action) {
                case "visible": return bool(item.isVisibleToUser());
                case "enabled": return bool(item.isEnabled());
                case "matches-state": return bool(matchesState(item, args.get(1)));
                default: throw new Failure("invalid");
            }
        }
        boolean only = op.equals("fill-only");
        if (args.size() != (op.equals("fill") || conditional ? 2 : 1) || !only && !args.get(0).matches("[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}"))
            throw new Failure("invalid");
        String id = only ? "" : args.get(0);
        if (op.equals("label")) {
            for (AccessibilityNodeInfo n : root.findAccessibilityNodeInfosByText(id)) {
                if (owned(n) && !n.isPassword() && ((n.getText() != null && id.contentEquals(n.getText())) ||
                        (n.getContentDescription() != null && id.contentEquals(n.getContentDescription())))) return bool(true);
            }
            return bool(false);
        }
        String resource = target + ":id/" + id;
        if (op.equals("tap") || op.equals("tap-when")) {
            AccessibilityNodeInfo button = readyButton(root, resource, id, conditional);
            if (conditional && !matchesState(button, args.get(1))) throw new Failure("changed");
            check();
            if (!button.performAction(AccessibilityNodeInfo.ACTION_CLICK)) throw new Failure("clickRefused");
            return new String[0];
        }
        List<AccessibilityNodeInfo> matches = only ? walk(root, "", Match.FIELD) : named(root, resource, id);
        if (op.equals("count")) return new String[]{Integer.toString(Math.min(2, matches.size()))};
        // Count and visibility are separate requests. An absent control in
        // a readable, owned window is invisible. A missing window is an error.
        if (op.equals("visible") && matches.isEmpty()) return bool(false);
        if (matches.size() != 1) throw new Failure(matches.isEmpty() ? "missing" : "ambiguous");
        AccessibilityNodeInfo node = matches.get(0);
        boolean bare = only || id.equals(node.getViewIdResourceName());
        switch (op) {
            case "matches-state": return bool(matchesState(node, args.get(1)));
            case "visible": return bool(node.isVisibleToUser());
            case "enabled": return bool(node.isEnabled());
            case "checked":
                AccessibilityNodeInfo box = acting(node, bare, CHECK);
                if (box == null) throw new Failure("unsupported");
                return bool(box.isChecked());
            case "text":
                // Under a bare name the text is the field's below it, and a
                // label is the node's description (Flutter sets no text on one).
                AccessibilityNodeInfo shown = bare && !node.isEditable() && node.getText() == null ? acting(node, true, EDIT) : node;
                if (shown == null) shown = node;
                if (shown.isPassword()) throw new Failure("unsupported");
                if (shown.isEditable() && (shown.isShowingHintText() || shown.getText() == null)) return new String[]{""};
                CharSequence read = shown.getText() == null && bare ? shown.getContentDescription() : shown.getText();
                if (read == null || read.length() > 4096) throw new Failure("unsupported");
                String text = read.toString();
                if (text.getBytes(StandardCharsets.UTF_8).length > 4096) throw new Failure("unsupported");
                return new String[]{text};
            case "fill-only":
            case "fill":
                String value = args.get(only ? 0 : 1);
                AccessibilityNodeInfo field = acting(node, bare, EDIT);
                // On the first Flutter frame only the wrapper may exist. Resolve the
                // one editable child before any focus event, as for a button.
                for (int i = 0; bare && field == null && i < 20; i++) {
                    check();
                    Thread.sleep(100);
                    if (!ui.clearCache()) continue;
                    root = ui.getRootInActiveWindow();
                    if (!owned(root) || root.getWindowId() != node.getWindowId()) throw new Failure("changed");
                    matches = named(root, resource, id);
                    if (matches.size() != 1 || !id.equals(matches.get(0).getViewIdResourceName())) throw new Failure("changed");
                    field = acting(matches.get(0), true, EDIT);
                }
                if (field == null || value.getBytes(StandardCharsets.UTF_8).length > 4096 ||
                        value.matches("(?s).*\\p{Cc}.*")) throw new Failure("unsupported");
                if (!bare) field = readyField(field, resource, false);
                // A password field shows its mask: the write is checked by length only.
                boolean secret = field.isPassword();
                if (!field.isVisibleToUser() || !field.isEnabled()) throw new Failure("notHittable");
                // Focus may run validation or replace the control. Never retarget the write.
                check();
                // A Flutter field has no focus action: it takes the input focus
                // through its click, and shows it with a later frame (3 s at most).
                boolean focusing = !field.isFocused();
                if (focusing && !field.performAction(AccessibilityNodeInfo.ACTION_FOCUS)) {
                    check();
                    if (!bare || !field.performAction(AccessibilityNodeInfo.ACTION_CLICK)) throw new Failure("focusRefused");
                }
                if (!bare) {
                    field = readyField(field, resource, true);
                } else for (int i = 0; ; i++) {
                    check();
                    if (ui.clearCache() && field.refresh() && field.isFocused()) break;
                    if (i == 30) throw new Failure("focusLost");
                    Thread.sleep(100);
                }
                // A Flutter input connection can still be attaching after
                // focus. Let the IME window appear, then refresh before the
                // single write. A hardware keyboard may have no IME window.
                if (bare && focusing) {
                    for (int i = 0; i < 15; i++) {
                        check();
                        if (keyboardVisible()) break;
                        Thread.sleep(100);
                    }
                    Thread.sleep(500);
                    check();
                    if (!ui.clearCache() || !field.refresh() || !field.isFocused()) throw new Failure("focusDetached");
                }
                if (!owned(field) || !field.isVisibleToUser() || !field.isEnabled() || !field.isEditable() || field.isPassword() != secret ||
                        (!bare && !resource.equals(field.getViewIdResourceName()))) throw new Failure("fieldChanged");
                if (bare) {
                    root = ui.getRootInActiveWindow();
                    if (!owned(root)) throw new Failure("windowChanged");
                    matches = only ? walk(root, "", Match.FIELD) : named(root, resource, id);
                    if (matches.size() != 1 || !field.equals(acting(matches.get(0), bare, EDIT))) throw new Failure("fieldReplaced");
                }
                Bundle input = new Bundle();
                input.putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, value);
                check();
                if (!field.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, input)) throw new Failure("writeRefused");
                final AccessibilityNodeInfo written = field;
                boolean persisted = textPersists(bare, new Observation() {
                    @Override boolean matches() throws Exception {
                        check();
                        if (!ui.clearCache() || !written.refresh() || !owned(written) || written.isPassword() != secret ||
                                !written.isEditable() || (!bare && !resource.equals(written.getViewIdResourceName()))) throw new Failure("readChanged");
                        return shows(written, value);
                    }
                });
                if (!persisted) throw new Failure("notPersisted");
                return new String[0];
            default: throw new Failure("invalid");
        }
    }
}
