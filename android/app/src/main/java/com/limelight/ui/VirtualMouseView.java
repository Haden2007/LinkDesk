package com.limelight.ui;

import android.annotation.SuppressLint;
import android.content.Context;
import android.content.res.ColorStateList;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.util.AttributeSet;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewConfiguration;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;

import com.limelight.R;
import com.limelight.nvstream.NvConnection;
import com.limelight.nvstream.input.MouseButtonPacket;

public final class VirtualMouseView extends FrameLayout {
    private static final int PANEL = 0xF525201D;
    private static final int KEY = 0xFF463932;
    private static final int INK = 0xFFFFF3E9;
    private static final int ACCENT = 0xFFFFA957;
    private static final int WHEEL_LIMIT = 33;
    private static final int WHEEL_DEAD_ZONE = 6;

    private final Button compact;
    private final FrameLayout panel;
    private final LinearLayout keys;
    private final Button close;
    private final Button wheel;
    private final View pointer;
    private final WheelPad wheelPad;
    private final int touchSlop;
    private StreamView stream;
    private NvConnection connection;
    private Runnable cancelScreenTouches;
    private boolean expanded;
    private float anchorX = -1, anchorY = -1;
    private float startX, startY, startAnchorX, startAnchorY;
    private boolean dragging;
    private boolean wheelOpen;
    private View movingView;
    private View scrollingView;
    private float wheelX, wheelY, wheelStartX, wheelStartY;
    private boolean wheelSwiped;

    public VirtualMouseView(Context context, AttributeSet attrs) {
        super(context, attrs);
        touchSlop = ViewConfiguration.get(context).getScaledTouchSlop();
        setMotionEventSplittingEnabled(false);

        compact = button(R.id.linkdeskMouseCompact, R.string.linkdesk_mouse_open);
        compact.setText("");
        compact.setContentDescription(context.getText(R.string.linkdesk_mouse_open));
        Drawable icon = context.getDrawable(R.drawable.linkdesk_virtual_mouse);
        compact.setCompoundDrawablesWithIntrinsicBounds(null, icon, null, null);
        addView(compact, new LayoutParams(dp(56), dp(48)));
        compact.setOnClickListener(view -> {
            cancelScreenTouches.run();
            expanded = true;
            updateMode();
            sendPosition();
        });
        compact.setOnTouchListener(this::move);

        panel = new FrameLayout(context);
        panel.setId(R.id.linkdeskMousePanel);
        panel.setBackground(surface(PANEL, 14));
        panel.setClickable(true);
        addView(panel, new LayoutParams(dp(180), dp(108)));
        keys = new LinearLayout(context);
        keys.setOrientation(LinearLayout.VERTICAL);
        keys.setPadding(dp(4), dp(4), dp(4), dp(4));
        panel.addView(keys, new LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT));
        LinearLayout top = addRow();
        addMouseButton(top, R.id.linkdeskMouseLeft, R.string.linkdesk_mouse_left, MouseButtonPacket.BUTTON_LEFT);
        wheel = button(R.id.linkdeskMouseWheel, R.string.linkdesk_mouse_wheel);
        wheel.setText("▲\n▼");
        wheel.setContentDescription(context.getText(R.string.linkdesk_mouse_wheel_hint));
        wheel.setOnClickListener(view -> scroll(120, 0));
        wheel.setOnTouchListener(this::scrollTouch);
        addKey(top, wheel);
        addMouseButton(top, R.id.linkdeskMouseRight, R.string.linkdesk_mouse_right, MouseButtonPacket.BUTTON_RIGHT);

        LinearLayout bottom = addRow();
        Button grip = button(R.id.linkdeskMouseGrip, R.string.linkdesk_mouse_drag);
        grip.setOnTouchListener(this::move);
        addKey(bottom, grip);
        addMouseButton(bottom, R.id.linkdeskMouseMiddle, R.string.linkdesk_mouse_middle, MouseButtonPacket.BUTTON_MIDDLE);
        View spacer = new View(context);
        addKey(bottom, spacer);

        wheelPad = new WheelPad(context);
        wheelPad.setId(R.id.linkdeskMouseWheelPad);
        wheelPad.setContentDescription(context.getText(R.string.linkdesk_mouse_wheel_pad));
        wheelPad.setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_YES);
        wheelPad.setOnTouchListener(this::scrollTouch);
        LayoutParams padLayout = new LayoutParams(dp(106), dp(100), Gravity.CENTER);
        panel.addView(wheelPad, padLayout);
        close = button(R.id.linkdeskMouseClose, R.string.linkdesk_mouse_close);
        close.setText("×");
        close.setTextSize(19);
        LayoutParams closeLayout = new LayoutParams(dp(52), dp(48), Gravity.BOTTOM | Gravity.RIGHT);
        closeLayout.rightMargin = dp(4);
        closeLayout.bottomMargin = dp(4);
        panel.addView(close, closeLayout);
        close.setOnClickListener(view -> {
            if (wheelOpen) {
                stopScrolling();
                wheelOpen = false;
            } else {
                expanded = false;
            }
            updateMode();
        });

        pointer = new PointerHandle(context);
        pointer.setId(R.id.linkdeskMousePointer);
        pointer.setContentDescription(context.getText(R.string.linkdesk_mouse_pointer));
        pointer.setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_YES);
        pointer.setOnTouchListener(this::move);
        addView(pointer, new LayoutParams(dp(48), dp(48)));
        updateMode();
    }

    private GradientDrawable surface(int color, int radius) {
        GradientDrawable result = new GradientDrawable();
        result.setColor(color);
        result.setCornerRadius(dp(radius));
        return result;
    }

    private Button button(int id, int text) {
        Button button = new Button(getContext());
        button.setId(id);
        button.setText(text);
        button.setTextSize(12);
        button.setTextColor(INK);
        button.setAllCaps(false);
        button.setPadding(0, 0, 0, 0);
        button.setFocusable(false);
        button.setBackground(new RippleDrawable(ColorStateList.valueOf(0x55FFA957), surface(KEY, 8), null));
        return button;
    }

    private LinearLayout addRow() {
        LinearLayout row = new LinearLayout(getContext());
        keys.addView(row, new LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, dp(50)));
        return row;
    }

    private void addKey(LinearLayout row, View view) {
        LinearLayout.LayoutParams size = new LinearLayout.LayoutParams(0, dp(48), 1);
        size.setMargins(dp(2), dp(1), dp(2), dp(1));
        row.addView(view, size);
    }

    private void addMouseButton(LinearLayout row, int id, int title, byte code) {
        Button button = button(id, title);
        button.setOnClickListener(view -> {
            if (sendPosition()) {
                connection.sendMouseButtonDown(code);
                connection.sendMouseButtonUp(code);
            }
        });
        if (code != MouseButtonPacket.BUTTON_MIDDLE) button.setOnTouchListener(this::move);
        addKey(row, button);
    }

    public void bind(StreamView stream, NvConnection connection, Runnable cancelScreenTouches) {
        this.stream = stream;
        this.connection = connection;
        this.cancelScreenTouches = cancelScreenTouches;
        stream.addOnLayoutChangeListener((view, left, top, right, bottom,
                oldLeft, oldTop, oldRight, oldBottom) -> positionControls());
    }

    public void setAvailable(boolean available) {
        if (!available) {
            stopScrolling();
            movingView = null;
            wheelOpen = false;
            updateMode();
        }
        setVisibility(available ? VISIBLE : GONE);
    }

    public boolean usesVirtualButtons() {
        return expanded && getVisibility() == VISIBLE;
    }

    @Override
    public void onWindowFocusChanged(boolean hasFocus) {
        super.onWindowFocusChanged(hasFocus);
        if (!hasFocus) {
            movingView = null;
            stopScrolling();
        }
    }

    @Override
    protected void onDetachedFromWindow() {
        stopScrolling();
        super.onDetachedFromWindow();
    }

    @Override
    protected void onLayout(boolean changed, int left, int top, int right, int bottom) {
        super.onLayout(changed, left, top, right, bottom);
        positionControls();
    }

    private void updateMode() {
        compact.setVisibility(expanded ? GONE : VISIBLE);
        panel.setVisibility(expanded ? VISIBLE : GONE);
        pointer.setVisibility(expanded ? VISIBLE : GONE);
        keys.setVisibility(wheelOpen && scrollingView != wheel ? INVISIBLE : VISIBLE);
        keys.setAlpha(wheelOpen ? 0f : 1f);
        wheelPad.setVisibility(wheelOpen ? VISIBLE : GONE);
        close.setContentDescription(getContext().getText(wheelOpen ? R.string.linkdesk_mouse_close_wheel : R.string.linkdesk_mouse_close));
        positionControls();
    }

    private void positionControls() {
        if (getWidth() == 0 || getHeight() == 0) return;
        if (anchorX < 0) {
            anchorX = getWidth() - dp(38);
            anchorY = getHeight() * .5f;
        }
        anchorX = clamp(anchorX, dp(24), getWidth() - dp(24));
        anchorY = clamp(anchorY, dp(24), getHeight() - dp(24));
        compact.setTranslationX(clamp(anchorX - dp(28), 0, getWidth() - dp(56)));
        compact.setTranslationY(anchorY - dp(24));
        float targetX = targetX();
        float targetY = targetY();
        pointer.setTranslationX(targetX - dp(24));
        pointer.setTranslationY(targetY - dp(24));
        float x = targetX + dp(24);
        if (x + dp(180) > getWidth() - dp(8)) x = targetX - dp(204);
        panel.setTranslationX(clamp(x, dp(8), getWidth() - dp(188)));
        panel.setTranslationY(clamp(targetY + dp(24), dp(8), getHeight() - dp(116)));
    }

    private float targetX() {
        if (stream == null || stream.getWidth() == 0) return anchorX;
        return clamp(anchorX, stream.getX(), stream.getX() + stream.getWidth() - 1);
    }

    private float targetY() {
        if (stream == null || stream.getHeight() == 0) return anchorY;
        return clamp(anchorY, stream.getY(), stream.getY() + stream.getHeight() - 1);
    }

    @SuppressLint("ClickableViewAccessibility")
    private boolean move(View view, MotionEvent event) {
        if (wheelOpen || scrollingView != null) return true;
        switch (event.getActionMasked()) {
            case MotionEvent.ACTION_DOWN:
                view.requestUnbufferedDispatch(event);
                movingView = view;
                startX = event.getRawX();
                startY = event.getRawY();
                startAnchorX = anchorX;
                startAnchorY = anchorY;
                dragging = false;
                break;
            case MotionEvent.ACTION_MOVE:
                if (movingView != view) break;
                float dx = event.getRawX() - startX;
                float dy = event.getRawY() - startY;
                dragging |= Math.hypot(dx, dy) >= touchSlop;
                if (dragging) {
                    anchorX = startAnchorX + dx;
                    anchorY = startAnchorY + dy;
                    positionControls();
                    if (expanded) sendPosition();
                }
                break;
            case MotionEvent.ACTION_UP:
                if (movingView == view && !dragging && view.hasOnClickListeners()) view.performClick();
                movingView = null;
                break;
            case MotionEvent.ACTION_CANCEL:
            case MotionEvent.ACTION_POINTER_DOWN:
                movingView = null;
                break;
        }
        return true;
    }

    @SuppressLint("ClickableViewAccessibility")
    private boolean scrollTouch(View view, MotionEvent event) {
        if (movingView != null) return true;
        switch (event.getActionMasked()) {
            case MotionEvent.ACTION_DOWN:
                view.requestUnbufferedDispatch(event);
                scrollingView = view;
                wheelStartX = event.getRawX();
                wheelStartY = event.getRawY();
                wheelSwiped = false;
                if (!wheelOpen) postDelayed(openWheel, ViewConfiguration.getLongPressTimeout());
                break;
            case MotionEvent.ACTION_MOVE:
                if (scrollingView != view) break;
                float dx = event.getRawX() - wheelStartX;
                float dy = event.getRawY() - wheelStartY;
                if (wheelOpen) {
                    boolean vertical = Math.abs(dy) >= Math.abs(dx);
                    float displacement = (vertical ? dy : dx) / getResources().getDisplayMetrics().density;
                    float limit = clamp(displacement, -WHEEL_LIMIT, WHEEL_LIMIT);
                    boolean wasCentered = wheelCentered();
                    wheelX = vertical ? 0 : limit;
                    wheelY = vertical ? limit : 0;
                    wheelPad.invalidate();
                    if (wasCentered && !wheelCentered()) repeatScroll.run();
                    if (wheelCentered()) removeCallbacks(repeatScroll);
                } else if (Math.hypot(dx, dy) >= touchSlop || wheelSwiped) {
                    removeCallbacks(openWheel);
                    wheelSwiped = true;
                    int steps = (int)(dy / dp(12));
                    if (steps != 0) {
                        wheelStartY += steps * dp(12);
                        scroll(-steps * 120, 0);
                    }
                }
                break;
            case MotionEvent.ACTION_UP:
                if (scrollingView == view && !wheelOpen && !wheelSwiped) {
                    if (event.getY() < view.getHeight() / 2f) view.performClick();
                    else scroll(-120, 0);
                }
                stopScrolling();
                break;
            case MotionEvent.ACTION_CANCEL:
            case MotionEvent.ACTION_POINTER_DOWN:
                stopScrolling();
                break;
        }
        return true;
    }

    private boolean wheelCentered() {
        return Math.abs(wheelX) < WHEEL_DEAD_ZONE && Math.abs(wheelY) < WHEEL_DEAD_ZONE;
    }

    private final Runnable openWheel = () -> {
        wheelOpen = true;
        updateMode();
    };

    private final Runnable repeatScroll = new Runnable() {
        @Override
        public void run() {
            if (scrollingView == null || wheelCentered() || !usesVirtualButtons()) return;
            scroll(Math.round(-3 * wheelY), Math.round(3 * wheelX));
            postDelayed(this, 50);
        }
    };

    private void stopScrolling() {
        removeCallbacks(openWheel);
        removeCallbacks(repeatScroll);
        scrollingView = null;
        wheelX = wheelY = 0;
        if (wheelOpen) updateMode();
        wheelPad.invalidate();
    }

    private boolean sendPosition() {
        if (!usesVirtualButtons() || stream == null || stream.getWidth() < 2 || stream.getHeight() < 2) return false;
        int width = Math.min(stream.getWidth(), Short.MAX_VALUE);
        int height = Math.min(stream.getHeight(), Short.MAX_VALUE);
        short x = (short)Math.round(clamp((targetX() - stream.getX()) * width / stream.getWidth(), 0, width - 1));
        short y = (short)Math.round(clamp((targetY() - stream.getY()) * height / stream.getHeight(), 0, height - 1));
        connection.sendMousePosition(x, y, (short)width, (short)height);
        return true;
    }

    private void scroll(int vertical, int horizontal) {
        if (!sendPosition()) return;
        if (vertical != 0) connection.sendMouseHighResScroll((short)clamp(vertical, Short.MIN_VALUE, Short.MAX_VALUE));
        if (horizontal != 0) connection.sendMouseHighResHScroll((short)clamp(horizontal, Short.MIN_VALUE, Short.MAX_VALUE));
    }

    private int dp(float value) {
        return Math.round(value * getResources().getDisplayMetrics().density);
    }

    private static float clamp(float value, float low, float high) {
        return Math.max(low, Math.min(value, high));
    }

    private final class PointerHandle extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Path arrow = new Path();

        PointerHandle(Context context) {
            super(context);
            arrow.moveTo(0, 0);
            arrow.lineTo(3, 18);
            arrow.lineTo(7, 12);
            arrow.lineTo(15, 12);
            arrow.close();
        }

        @Override
        protected void onDraw(Canvas canvas) {
            canvas.save();
            canvas.translate(getWidth() / 2f, getHeight() / 2f);
            float density = getResources().getDisplayMetrics().density;
            canvas.scale(density, density);
            paint.setStyle(Paint.Style.STROKE);
            paint.setStrokeWidth(2);
            paint.setColor(PANEL);
            canvas.drawPath(arrow, paint);
            paint.setStyle(Paint.Style.FILL);
            paint.setColor(ACCENT);
            canvas.drawPath(arrow, paint);
            canvas.restore();
        }
    }

    private final class WheelPad extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);

        WheelPad(Context context) {
            super(context);
        }

        @Override
        protected void onDraw(Canvas canvas) {
            canvas.save();
            canvas.translate(getWidth() / 2f, getHeight() / 2f);
            float density = getResources().getDisplayMetrics().density;
            canvas.scale(density, density);
            paint.setColor(KEY);
            canvas.drawRoundRect(-47, -15, 47, 15, 9, 9, paint);
            canvas.drawRoundRect(-15, -47, 15, 47, 9, 9, paint);
            paint.setColor(INK);
            paint.setStrokeWidth(1.6f);
            for (int i = 0; i < 4; i++) {
                canvas.drawLine(-4, -35, 0, -40, paint);
                canvas.drawLine(0, -40, 4, -35, paint);
                canvas.rotate(90);
            }
            paint.setColor(ACCENT);
            canvas.drawCircle(wheelX, wheelY, 8, paint);
            canvas.restore();
        }
    }
}
