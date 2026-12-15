package com.limelight.ui;

import android.annotation.SuppressLint;
import android.content.Context;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.StateListDrawable;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ToggleButton;

import com.limelight.R;
import com.limelight.nvstream.input.KeyboardPacket;

import java.util.Arrays;
import java.util.EnumMap;

public final class ComputerKeyboardView extends LinearLayout {
    public interface Listener {
        boolean press(int keyCode, int[] modifierKeys, byte modifierMask);
        void release();
    }

    private enum Modifier {
        CTRL("Ctrl", KeyEvent.KEYCODE_CTRL_LEFT, KeyboardPacket.MODIFIER_CTRL),
        SHIFT("Shift", KeyEvent.KEYCODE_SHIFT_LEFT, KeyboardPacket.MODIFIER_SHIFT),
        ALT("Alt", KeyEvent.KEYCODE_ALT_LEFT, KeyboardPacket.MODIFIER_ALT),
        WIN("Win", KeyEvent.KEYCODE_META_LEFT, KeyboardPacket.MODIFIER_META);

        final String title;
        final int keyCode;
        final byte mask;

        Modifier(String title, int keyCode, byte mask) {
            this.title = title;
            this.keyCode = keyCode;
            this.mask = mask;
        }
    }

    private static final int PANEL_COLOR = 0xF21A1D22;
    private static final int KEY_COLOR = 0xFF343942;
    private static final int TEXT_COLOR = 0xFFF9F4EF;

    private final Listener listener;
    private final EnumMap<Modifier, ToggleButton> modifierButtons = new EnumMap<>(Modifier.class);
    private final LinearLayout typingKeys;
    private final LinearLayout functionKeys;
    private final Button typingTab;
    private final Button functionTab;
    private final int keyRowHeight;
    private Button heldButton;
    private int heldPointer;
    private boolean completingTouch;

    public ComputerKeyboardView(Context context, Listener listener) {
        super(context);
        this.listener = listener;
        int screenHeight = getResources().getConfiguration().screenHeightDp;
        // Keep the keyboard from covering most of the desktop on short landscape screens.
        keyRowHeight = Math.max(25, Math.min(39, (screenHeight * 47 / 100 - 54) / 5));
        setOrientation(VERTICAL);
        setLayoutDirection(LAYOUT_DIRECTION_LTR);
        setPadding(dp(8), dp(5), dp(8), dp(6));
        setBackgroundColor(PANEL_COLOR);
        setClickable(true);

        LinearLayout header = makeRow(this, 39);
        header.setGravity(Gravity.CENTER);
        typingTab = headerButton(header, R.string.linkdesk_keyboard_typing, 82);
        functionTab = headerButton(header, R.string.linkdesk_keyboard_functions, 108);

        typingKeys = makePage();
        functionKeys = makePage();
        buildTypingKeys();
        buildFunctionKeys();
        buildModifierRow();
        typingTab.setOnClickListener(view -> showFunctions(false));
        functionTab.setOnClickListener(view -> showFunctions(true));
        showFunctions(false);
    }

    public void reset() {
        releaseHeldKey();
        clearModifiers();
    }

    private void showFunctions(boolean show) {
        releaseHeldKey();
        typingKeys.setVisibility(show ? GONE : VISIBLE);
        functionKeys.setVisibility(show ? VISIBLE : GONE);
        typingTab.setSelected(!show);
        functionTab.setSelected(show);
    }

    private LinearLayout makePage() {
        LinearLayout page = new LinearLayout(getContext());
        page.setOrientation(VERTICAL);
        addView(page, new LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT));
        return page;
    }

    private LinearLayout makeRow(LinearLayout parent, int height) {
        LinearLayout row = new LinearLayout(getContext());
        row.setGravity(Gravity.CENTER_VERTICAL);
        parent.addView(row, new LayoutParams(LayoutParams.MATCH_PARENT, dp(height)));
        return row;
    }

    private void buildTypingKeys() {
        LinearLayout digits = makeRow(typingKeys, keyRowHeight);
        for (char number : "1234567890".toCharArray()) {
            addKey(digits, String.valueOf(number), KeyEvent.KEYCODE_0 + number - '0');
        }
        addKey(digits, "⌫", KeyEvent.KEYCODE_DEL, 1.25f, R.string.linkdesk_keyboard_backspace);

        LinearLayout upper = makeRow(typingKeys, keyRowHeight);
        addKey(upper, "Tab", KeyEvent.KEYCODE_TAB);
        addLetters(upper, "QWERTYUIOP");
        LinearLayout middle = makeRow(typingKeys, keyRowHeight);
        addLetters(middle, "ASDFGHJKL");
        addKey(middle, "↵", KeyEvent.KEYCODE_ENTER, 1.25f, R.string.linkdesk_keyboard_enter);
        LinearLayout lower = makeRow(typingKeys, keyRowHeight);
        addLetters(lower, "ZXCVBNM");
        addKey(lower, ",", KeyEvent.KEYCODE_COMMA);
        addKey(lower, ".", KeyEvent.KEYCODE_PERIOD);
        addKey(lower, "/", KeyEvent.KEYCODE_SLASH);
    }

    private void buildFunctionKeys() {
        LinearLayout first = makeRow(functionKeys, keyRowHeight);
        addKey(first, "Esc", KeyEvent.KEYCODE_ESCAPE);
        for (int index = 1; index <= 6; index++) addKey(first, "F" + index, KeyEvent.KEYCODE_F1 + index - 1);
        LinearLayout second = makeRow(functionKeys, keyRowHeight);
        for (int index = 7; index <= 12; index++) addKey(second, "F" + index, KeyEvent.KEYCODE_F1 + index - 1);
        addKey(second, "PrtSc", KeyEvent.KEYCODE_SYSRQ);

        LinearLayout navigation = makeRow(functionKeys, keyRowHeight);
        addKey(navigation, "Ins", KeyEvent.KEYCODE_INSERT);
        addKey(navigation, "Del", KeyEvent.KEYCODE_FORWARD_DEL);
        addKey(navigation, "Home", KeyEvent.KEYCODE_MOVE_HOME);
        addKey(navigation, "End", KeyEvent.KEYCODE_MOVE_END);
        addKey(navigation, "PgUp", KeyEvent.KEYCODE_PAGE_UP);
        addKey(navigation, "PgDn", KeyEvent.KEYCODE_PAGE_DOWN);
        addKey(navigation, "←", KeyEvent.KEYCODE_DPAD_LEFT, 1, R.string.linkdesk_keyboard_left);
        addKey(navigation, "↑", KeyEvent.KEYCODE_DPAD_UP, 1, R.string.linkdesk_keyboard_up);
        addKey(navigation, "↓", KeyEvent.KEYCODE_DPAD_DOWN, 1, R.string.linkdesk_keyboard_down);
        addKey(navigation, "→", KeyEvent.KEYCODE_DPAD_RIGHT, 1, R.string.linkdesk_keyboard_right);

        LinearLayout punctuation = makeRow(functionKeys, keyRowHeight);
        addKey(punctuation, "`", KeyEvent.KEYCODE_GRAVE);
        addKey(punctuation, "-", KeyEvent.KEYCODE_MINUS);
        addKey(punctuation, "=", KeyEvent.KEYCODE_EQUALS);
        addKey(punctuation, "[", KeyEvent.KEYCODE_LEFT_BRACKET);
        addKey(punctuation, "]", KeyEvent.KEYCODE_RIGHT_BRACKET);
        addKey(punctuation, "\\", KeyEvent.KEYCODE_BACKSLASH);
        addKey(punctuation, ";", KeyEvent.KEYCODE_SEMICOLON);
        addKey(punctuation, "'", KeyEvent.KEYCODE_APOSTROPHE);
    }

    private void buildModifierRow() {
        LinearLayout row = makeRow(this, keyRowHeight + 4);
        for (Modifier modifier : Modifier.values()) {
            ToggleButton button = new ToggleButton(getContext());
            button.setTextOn(modifier.title);
            button.setTextOff(modifier.title);
            button.setText(modifier.title);
            styleButton(button);
            row.addView(button, keyParams(0, 1));
            modifierButtons.put(modifier, button);
        }
        addKey(row, getContext().getString(R.string.linkdesk_keyboard_space), KeyEvent.KEYCODE_SPACE, 3, 0);
    }

    private void addLetters(LinearLayout row, String letters) {
        for (char letter : letters.toCharArray()) {
            addKey(row, String.valueOf(letter), KeyEvent.KEYCODE_A + letter - 'A');
        }
    }

    private Button headerButton(LinearLayout row, int label, int width) {
        Button button = new Button(getContext());
        styleButton(button);
        button.setText(label);
        row.addView(button, keyParams(dp(width), 0));
        return button;
    }

    private void addKey(LinearLayout row, String label, int code) {
        addKey(row, label, code, 1, 0);
    }

    @SuppressLint("ClickableViewAccessibility")
    private void addKey(LinearLayout row, String label, int code, float weight, int description) {
        Button button = new Button(getContext());
        styleButton(button);
        button.setText(label);
        if (description != 0) button.setContentDescription(getContext().getText(description));
        button.setOnClickListener(view -> {
            // TalkBack and keyboard focus produce a click without a preceding touch.
            if (!completingTouch && pressKey(button, code, -1)) releaseHeldKey();
        });
        button.setOnTouchListener((view, event) -> handleKeyTouch(button, code, event));
        row.addView(button, keyParams(0, weight));
    }

    private boolean handleKeyTouch(Button button, int code, MotionEvent event) {
        int action = event.getActionMasked();
        int pointer = event.getPointerId(event.getActionIndex());
        if (action == MotionEvent.ACTION_DOWN) {
            if (heldButton == button) releaseHeldKey();
            pressKey(button, code, pointer);
        } else if (heldButton == button && (action == MotionEvent.ACTION_CANCEL ||
                ((action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_POINTER_UP) && heldPointer == pointer))) {
            releaseHeldKey();
            if (action != MotionEvent.ACTION_CANCEL && (event.getFlags() & MotionEvent.FLAG_CANCELED) == 0) {
                completingTouch = true;
                button.performClick();
                completingTouch = false;
            }
        }
        return true;
    }

    private boolean pressKey(Button button, int code, int pointer) {
        if (heldButton != null) return false;
        int[] selected = new int[modifierButtons.size()];
        int count = 0;
        byte mask = 0;
        for (Modifier modifier : Modifier.values()) {
            if (modifierButtons.get(modifier).isChecked()) {
                selected[count++] = modifier.keyCode;
                mask |= modifier.mask;
            }
        }
        if (!listener.press(code, Arrays.copyOf(selected, count), mask)) return false;
        heldButton = button;
        heldPointer = pointer;
        button.setPressed(true);
        clearModifiers();
        return true;
    }

    private void releaseHeldKey() {
        if (heldButton == null) return;
        listener.release();
        heldButton.setPressed(false);
        heldButton = null;
    }

    private void clearModifiers() {
        for (ToggleButton button : modifierButtons.values()) button.setChecked(false);
    }

    private LayoutParams keyParams(int width, float weight) {
        LayoutParams params = new LayoutParams(width, LayoutParams.MATCH_PARENT, weight);
        params.setMargins(dp(2), dp(2), dp(2), dp(2));
        return params;
    }

    private void styleButton(Button button) {
        button.setAllCaps(false);
        button.setSingleLine(true);
        button.setTextColor(TEXT_COLOR);
        button.setTextSize(13);
        button.setStateListAnimator(null);
        button.setMinimumWidth(0);
        button.setMinWidth(0);
        button.setMinimumHeight(0);
        button.setMinHeight(0);
        button.setPadding(dp(2), 0, dp(2), 0);
        int accent = getResources().getColor(R.color.linkdesk_orange);
        StateListDrawable state = new StateListDrawable();
        state.addState(new int[] {android.R.attr.state_pressed}, keyBackground(accent));
        state.addState(new int[] {android.R.attr.state_checked}, keyBackground(accent));
        state.addState(new int[] {android.R.attr.state_selected}, keyBackground(accent));
        state.addState(new int[] {android.R.attr.state_focused}, keyBackground(0xFF525964));
        state.addState(new int[0], keyBackground(KEY_COLOR));
        button.setBackground(state);
        button.setBackgroundTintList(null);
    }

    private GradientDrawable keyBackground(int color) {
        GradientDrawable shape = new GradientDrawable();
        shape.setColor(color);
        shape.setCornerRadius(dp(6));
        return shape;
    }

    private int dp(int value) {
        return Math.round(value * getResources().getDisplayMetrics().density);
    }
}
