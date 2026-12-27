package com.limelight;

import android.content.Context;
import android.content.res.ColorStateList;
import android.graphics.drawable.GradientDrawable;
import android.view.Gravity;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.SeekBar;
import android.widget.Switch;
import android.widget.TextView;

import com.limelight.preferences.PreferenceConfiguration;
import com.limelight.preferences.ResolutionDialog;

import java.util.LinkedHashMap;
import java.util.Map;

/** Local draft. Closing Display discards the draft without touching a running stream. */
final class StreamQualityPanel {
    interface Apply { void run(String size, int fps, int kbps, boolean adaptive); }
    private final LinearLayout panel;
    private final Context context;
    private final PreferenceConfiguration current;
    private final Map<String, Button> sizes = new LinkedHashMap<>();
    private final TextView resolution, bitrate, hint;
    private final Button custom, frames;
    private final SeekBar slider;
    private final Button apply;
    private String size;
    private int fps, kbps;
    private boolean adaptive;

    StreamQualityPanel(LinearLayout panel, PreferenceConfiguration config, Apply action) {
        this.panel = panel;
        context = panel.getContext();
        panel.removeAllViews();
        current = config;
        size = config.width + "x" + config.height;
        fps = config.fps;
        kbps = config.bitrate;
        adaptive = config.adaptiveRate;
        resolution = label();
        for (String[] group : new String[][] {{"1280x720","1920x1080","2560x1440"},
                                               {"1280x800","1920x1200","2560x1600"}}) {
            LinearLayout row = row();
            for (String value : group) addSize(row, value);
        }
        LinearLayout last = row();
        addSize(last, PreferenceConfiguration.RES_4K);
        custom = chip(last, context.getString(R.string.linkdesk_settings_custom_resolution));
        custom.setOnClickListener(v -> ResolutionDialog.show(context, size, this::selectSize));
        frames = chip(row(), "");
        frames.setOnClickListener(v -> {
            android.widget.PopupMenu menu = new android.widget.PopupMenu(context, v);
            for (String value : context.getResources().getStringArray(R.array.fps_values)) {
                int number = Integer.parseInt(value);
                menu.getMenu().add(1, number, number, value + " FPS").setCheckable(true).setChecked(number == fps);
            }
            menu.getMenu().setGroupCheckable(1, true, true);
            menu.setOnMenuItemClickListener(item -> {
                fps = item.getItemId();
                refresh();
                return true;
            });
            menu.show();
        });
        bitrate = label();
        slider = new SeekBar(context);
        slider.setMax(145);
        slider.setProgress(Math.round(kbps / 1000f) - 5);
        slider.setProgressTintList(ColorStateList.valueOf(0xffff8948));
        slider.setThumbTintList(ColorStateList.valueOf(0xffff8948));
        slider.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
            public void onProgressChanged(SeekBar bar, int progress, boolean user) {
                if (user) { kbps = (progress + 5) * 1000; refresh(); }
            }
            public void onStartTrackingTouch(SeekBar bar) {}
            public void onStopTrackingTouch(SeekBar bar) {}
        });
        panel.addView(slider, ViewGroup.LayoutParams.MATCH_PARENT, dp(40));
        Switch toggle = new Switch(context);
        toggle.setText(R.string.linkdesk_quality_auto);
        toggle.setTextSize(14);
        toggle.setTextColor(0xfffff1e8);
        toggle.setChecked(adaptive);
        toggle.setOnCheckedChangeListener((v, enabled) -> { adaptive = enabled; refresh(); });
        panel.addView(toggle, ViewGroup.LayoutParams.MATCH_PARENT, dp(44));
        hint = label();
        hint.setTextSize(12);
        hint.setTextColor(0xffe4dfde);
        apply = chip(row(), context.getString(R.string.linkdesk_quality_apply));
        apply.setTextSize(14);
        paint(apply, true);
        apply.setOnClickListener(v -> action.run(size, fps, kbps, adaptive));
        refresh();
    }

    private int dp(int value) {
        return Math.round(value * context.getResources().getDisplayMetrics().density);
    }

    private void addSize(LinearLayout row, String value) {
        Button button = chip(row, value.replace('x', '×'));
        sizes.put(value, button);
        button.setOnClickListener(v -> selectSize(value));
    }

    private void selectSize(String value) {
        size = value;
        refresh();
    }

    private LinearLayout row() {
        LinearLayout row = new LinearLayout(context);
        panel.addView(row, ViewGroup.LayoutParams.MATCH_PARENT, dp(44));
        return row;
    }

    private TextView label() {
        TextView label = new TextView(context);
        label.setTextSize(14);
        label.setTextColor(0xfffff1e8);
        label.setPadding(dp(4), dp(8), dp(4), dp(6));
        panel.addView(label);
        return label;
    }

    private Button chip(LinearLayout row, String title) {
        Button button = new Button(context);
        button.setTextSize(12);
        button.setAllCaps(false);
        button.setTextColor(0xffffffff);
        button.setGravity(Gravity.CENTER);
        button.setPadding(0, 0, 0, 0);
        button.setMinWidth(0);
        // setSingleLine() also enables a very wide horizontal text layout. A
        // centered label can then fall outside its chip before the first draw.
        button.setMaxLines(1);
        button.setHorizontallyScrolling(false);
        button.setText(title);
        button.setStateListAnimator(null);
        if (android.os.Build.VERSION.SDK_INT >= 26) {
            button.setAutoSizeTextTypeUniformWithConfiguration(9, 13, 1, android.util.TypedValue.COMPLEX_UNIT_SP);
        }
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, -1, 1);
        lp.setMargins(dp(2), dp(3), dp(2), dp(3));
        paint(button, false);
        row.addView(button, lp);
        return button;
    }

    private void paint(Button b, boolean selected) {
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(22));
        bg.setColor(selected ? 0xffb94812 : 0xff37353b);
        b.setBackground(bg);
        b.setSelected(selected);
    }

    private void refresh() {
        resolution.setText(context.getString(R.string.linkdesk_quality_size) + "  " + size.replace('x', '×'));
        frames.setText(context.getString(R.string.linkdesk_quality_fps) + "  " + fps + " FPS   ▾");
        String rate = kbps % 1000 == 0 ? Integer.toString(kbps / 1000) : Float.toString(kbps / 1000f);
        String rateLabel = context.getString(adaptive ? R.string.linkdesk_quality_limit : R.string.linkdesk_quality_rate);
        bitrate.setText(rateLabel + "  " + rate + " Mbps");
        slider.setContentDescription(bitrate.getText());
        sizes.forEach((value, b) -> { if (b.isSelected() != value.equals(size)) paint(b, value.equals(size)); });
        boolean customSize = !sizes.containsKey(size);
        if (custom.isSelected() != customSize) paint(custom, customSize);
        hint.setVisibility(adaptive ? android.view.View.VISIBLE : android.view.View.GONE);
        hint.setText(kbps > 60000 ? R.string.linkdesk_quality_range : R.string.linkdesk_quality_hint);
        boolean changed = !size.equals(current.width + "x" + current.height) || fps != current.fps ||
                kbps != current.bitrate || adaptive != current.adaptiveRate;
        apply.setEnabled(changed);
        apply.setAlpha(changed ? 1f : 0.45f);
    }
}
