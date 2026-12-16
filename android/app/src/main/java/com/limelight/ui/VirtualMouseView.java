package com.limelight.ui;

import android.annotation.SuppressLint;
import android.content.Context;
import android.content.res.ColorStateList;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.util.AttributeSet;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.View;
import android.widget.Button;
import android.widget.FrameLayout;

import com.limelight.R;
import com.limelight.nvstream.NvConnection;
import com.limelight.nvstream.input.MouseButtonPacket;

public final class VirtualMouseView extends FrameLayout {
    private static final int WHEEL_LIMIT = 38;
    private static final int WHEEL_DEAD_ZONE = 6;

    private final Button compact;
    private final FrameLayout panel;
    private final FrameLayout keys;
    private final Button close;
    private final Button wheel;
    private final View pointer;
    private final WheelPad wheelPad;
    private boolean railVisible;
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
        setMotionEventSplittingEnabled(false);

        compact = button(R.id.linkdeskMouseCompact, R.string.linkdesk_mouse_open);
        compact.setText("");
        compact.setBackgroundResource(R.drawable.linkdesk_virtual_mouse);
        addView(compact, box(0, 0, 46, 46));
        compact.setOnClickListener(view -> {
            cancelScreenTouches.run();
            anchorX = clamp(anchorX, dp(8), rightLimit()) - dp(18);
            anchorY = clamp(anchorY, dp(8), getHeight() - dp(134)) + dp(7);
            expanded = true;
            updateMode();
            sendPosition();
        });
        compact.setOnTouchListener(this::move);

        panel = new FrameLayout(context);
        panel.setId(R.id.linkdeskMousePanel);
        panel.setClickable(true);
        addView(panel, box(0, 0, 138, 126));
        keys = new FrameLayout(context);
        GradientDrawable body = surface(0xFFDEE9FB, 0);
        float top = dp(40), bottom = dp(28);
        body.setCornerRadii(new float[]{top,top,top,top,bottom,bottom,bottom,bottom});
        body.setStroke(dp(2), 0xFFB2B8C2);
        keys.setBackground(body);
        keys.setPadding(0, 0, 0, 0);
        panel.addView(keys, box(0, 0, 109, 121));
        addMouseButton(R.id.linkdeskMouseLeft, R.string.linkdesk_mouse_left, MouseButtonPacket.BUTTON_LEFT);
        addMouseButton(R.id.linkdeskMouseRight, R.string.linkdesk_mouse_right, MouseButtonPacket.BUTTON_RIGHT);
        divider(53, 1, 2, 68);
        divider(1, 69, 107, 2);
        Button grip = button(R.id.linkdeskMouseGrip, R.string.linkdesk_mouse_drag);
        grip.setText("");
        grip.setOnTouchListener(this::move);
        keys.addView(grip, box(1, 71, 107, 48));
        wheel = button(R.id.linkdeskMouseWheel, R.string.linkdesk_mouse_wheel);
        wheel.setText("▴\n▾");
        wheel.setTextSize(13);
        wheel.setLineSpacing(0, .86f);
        wheel.setContentDescription(context.getText(R.string.linkdesk_mouse_wheel_hint));
        wheel.setOnClickListener(view -> scroll(120, 0));
        wheel.setOnTouchListener(this::scrollTouch);
        centerKey(wheel, 10, 37);
        addMouseButton(R.id.linkdeskMouseMiddle, R.string.linkdesk_mouse_middle, MouseButtonPacket.BUTTON_MIDDLE);

        wheelPad = new WheelPad(context);
        wheelPad.setId(R.id.linkdeskMouseWheelPad);
        wheelPad.setContentDescription(context.getText(R.string.linkdesk_mouse_wheel_pad));
        wheelPad.setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_YES);
        wheelPad.setOnTouchListener(this::scrollTouch);
        panel.addView(wheelPad, box(0, 0, 120, 120));
        close = button(R.id.linkdeskMouseClose, R.string.linkdesk_mouse_close);
        close.setText("×");
        close.setTextColor(0xFFFFFFFF);
        close.setTextSize(20);
        close.setBackground(surface(0xC63D3D3D, 15));
        panel.addView(close, box(109, 0, 29, 29));
        close.setOnClickListener(view -> {
            if (wheelOpen) {
                stopScrolling();
                wheelOpen = false;
            } else {
                anchorX = panel.getX();
                anchorY = panel.getY();
                expanded = false;
            }
            updateMode();
        });
        pointer = new PointerHandle(context);
        pointer.setId(R.id.linkdeskMousePointer);
        pointer.setContentDescription(context.getText(R.string.linkdesk_mouse_pointer));
        pointer.setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_YES);
        addView(pointer, box(0, 0, 38, 38));
        updateMode();
    }

    private LayoutParams box(int x, int y, int width, int height) {
        LayoutParams lp = new LayoutParams(dp(width), dp(height), Gravity.TOP | Gravity.LEFT);
        lp.leftMargin = dp(x);
        lp.topMargin = dp(y);
        return lp;
    }

    private void divider(int x, int y, int w, int h) {
        View line = new View(getContext());
        line.setBackgroundColor(0xFF94979B);
        keys.addView(line, box(x, y, w, h));
    }

    private GradientDrawable surface(int color, int radius) {
        GradientDrawable result = new GradientDrawable();
        result.setColor(color);
        result.setCornerRadius(dp(radius));
        return result;
    }

    private Button button(int id, int text) {
        Button b = new Button(getContext());
        b.setId(id);
        b.setText(text);
        b.setContentDescription(getContext().getText(text));
        b.setTextSize(10);
        b.setTextColor(0xFF414B59);
        b.setGravity(Gravity.CENTER);
        b.setIncludeFontPadding(false);
        b.setAllCaps(false);
        b.setStateListAnimator(null);
        b.setFocusable(false);
        b.setBackground(null);
        b.setPadding(0, 0, 0, 0);
        return b;
    }

    private void centerKey(Button b, int y, int height) {
        GradientDrawable bg = surface(0xFFE9EFF6, 8);
        bg.setStroke(dp(2), 0xFF94979B);
        b.setBackground(new RippleDrawable(ColorStateList.valueOf(0x3368717B), bg, null));
        b.setTextColor(0xFF68717B);
        b.setPadding(0, 0, 0, 0);
        keys.addView(b, box(39, y, 29, height));
    }

    private void addMouseButton(int id, int title, byte code) {
        Button b = button(id, title);
        b.setOnClickListener(view -> {
            if (sendPosition()) {
                connection.sendMouseButtonDown(code);
                connection.sendMouseButtonUp(code);
            }
        });
        if (code == MouseButtonPacket.BUTTON_MIDDLE) {
            b.setText("═");
            b.setTextSize(18);
            centerKey(b, 55, 29);
        } else {
            boolean left = code == MouseButtonPacket.BUTTON_LEFT;
            b.setPadding(left ? 0 : dp(14), dp(12), left ? dp(14) : 0, 0);
            b.setOnTouchListener(this::move);
            keys.addView(b, box(left ? 1 : 55, 1, 53, 68));
        }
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
        pointer.setVisibility(expanded && !wheelOpen ? VISIBLE : GONE);
        keys.setVisibility(wheelOpen && scrollingView != wheel ? INVISIBLE : VISIBLE);
        keys.setAlpha(wheelOpen ? 0f : 1f);
        wheelPad.setVisibility(wheelOpen ? VISIBLE : GONE);
        close.setContentDescription(getContext().getText(wheelOpen ? R.string.linkdesk_mouse_close_wheel : R.string.linkdesk_mouse_close));
        positionControls();
    }

    public void setRailVisible(boolean visible) {
        railVisible = visible;
        positionControls();
    }

    private int rightLimit() {
        return getWidth() - dp(railVisible ? 206 : 146);
    }

    private void positionControls() {
        if (getWidth() == 0 || getHeight() == 0) return;
        if (!expanded) {
            if (anchorX < 0) {
                anchorX = getWidth() - dp(108);
                anchorY = getHeight() * .5f - dp(23);
            }
            anchorX = clamp(anchorX, dp(8), getWidth() - dp(railVisible ? 114 : 54));
            anchorY = clamp(anchorY, dp(8), getHeight() - dp(54));
            compact.setTranslationX(anchorX);
            compact.setTranslationY(anchorY);
            return;
        }
        anchorX = clamp(anchorX, 0, getWidth() - 1);
        anchorY = clamp(anchorY, 0, getHeight() - 1);
        float x = clamp(targetX() + dp(18), dp(8), rightLimit());
        float y = clamp(targetY() - dp(7), dp(8), getHeight() - dp(134));
        if (wheelOpen) {
            x = clamp(x - dp(6.5f), dp(8), rightLimit());
            y = clamp(y - dp(31.5f), dp(8), getHeight() - dp(128));
        }
        panel.setTranslationX(x);
        panel.setTranslationY(y);
        pointer.setTranslationX(targetX() - dp(15));
        pointer.setTranslationY(targetY() - dp(10));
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
                dragging |= Math.hypot(dx, dy) >= dp(expanded ? 3 : 5);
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
                if (!wheelOpen) postDelayed(openWheel, 380);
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
                } else if (Math.hypot(dx, dy) >= dp(9) || wheelSwiped) {
                    removeCallbacks(openWheel);
                    wheelSwiped = true;
                    int steps = (int)(dy / dp(10));
                    if (steps != 0) {
                        wheelStartY += steps * dp(10);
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
            postDelayed(this, 48);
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
            arrow.lineTo(1, 16);
            arrow.lineTo(5, 12);
            arrow.lineTo(9, 19);
            arrow.lineTo(13, 17);
            arrow.lineTo(9, 10);
            arrow.lineTo(16, 10);
            arrow.close();
        }

        @Override
        public boolean onTouchEvent(MotionEvent event) {
            // When the pointer reaches a screen edge, do not steal taps from the keys.
            if (event.getActionMasked() == MotionEvent.ACTION_DOWN &&
                    getX() + event.getX() >= panel.getX() && getX() + event.getX() < panel.getX() + panel.getWidth() &&
                    getY() + event.getY() >= panel.getY() && getY() + event.getY() < panel.getY() + panel.getHeight()) return false;
            return move(this, event);
        }

        @Override
        protected void onDraw(Canvas canvas) {
            canvas.save();
            canvas.translate(dp(15), dp(10));
            float density = getResources().getDisplayMetrics().density;
            canvas.scale(density, density);
            paint.setStyle(Paint.Style.STROKE);
            paint.setStrokeWidth(2.7f);
            paint.setColor(0xFF35383D);
            canvas.drawPath(arrow, paint);
            paint.setStyle(Paint.Style.FILL);
            paint.setColor(0xFFFFFFFF);
            canvas.drawPath(arrow, paint);
            canvas.restore();
        }
    }

    private final class WheelPad extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);

        private final Path cross = new Path();
        private final Path tick = new Path();

        WheelPad(Context context) {
            super(context);
            cross.moveTo(50, 2);
            cross.lineTo(70, 2);
            cross.quadTo(79, 2, 79, 11);
            cross.lineTo(79, 32);
            cross.quadTo(79, 41, 88, 41);
            cross.lineTo(109, 41);
            cross.quadTo(118, 41, 118, 50);
            cross.lineTo(118, 70);
            cross.quadTo(118, 79, 109, 79);
            cross.lineTo(88, 79);
            cross.quadTo(79, 79, 79, 88);
            cross.lineTo(79, 109);
            cross.quadTo(79, 118, 70, 118);
            cross.lineTo(50, 118);
            cross.quadTo(41, 118, 41, 109);
            cross.lineTo(41, 88);
            cross.quadTo(41, 79, 32, 79);
            cross.lineTo(11, 79);
            cross.quadTo(2, 79, 2, 70);
            cross.lineTo(2, 50);
            cross.quadTo(2, 41, 11, 41);
            cross.lineTo(32, 41);
            cross.quadTo(41, 41, 41, 32);
            cross.lineTo(41, 11);
            cross.quadTo(41, 2, 50, 2);
            cross.close();
            tick.moveTo(-3, -45);
            tick.lineTo(0, -50);
            tick.lineTo(3, -45);
            tick.close();
        }

        @Override
        protected void onDraw(Canvas canvas) {
            canvas.save();
            canvas.scale(getWidth() / 120f, getHeight() / 120f);
            paint.setStyle(Paint.Style.FILL);
            paint.setColor(0xEB181A1E);
            canvas.drawPath(cross, paint);
            paint.setStyle(Paint.Style.STROKE);
            paint.setStrokeWidth(2);
            paint.setColor(0xFFE4E5E6);
            canvas.drawPath(cross, paint);
            canvas.translate(60, 60);
            paint.setStyle(Paint.Style.FILL);
            paint.setColor(0xFFD0D1D4);
            for (int i = 0; i < 4; i++) {
                canvas.drawPath(tick, paint);
                canvas.rotate(90);
            }
            paint.setColor(0xFFFF984D);
            canvas.drawCircle(wheelX, wheelY, 15, paint);
            paint.setStyle(Paint.Style.STROKE);
            paint.setStrokeWidth(2.5f);
            paint.setColor(0xFFFFFFFF);
            canvas.drawCircle(wheelX, wheelY, 15, paint);
            canvas.restore();
        }
    }
}
