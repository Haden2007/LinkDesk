package com.limelight.preferences;

import android.app.AlertDialog;
import android.content.Context;
import android.view.LayoutInflater;
import android.view.View;
import android.widget.EditText;

import com.limelight.R;

/** Shared editor. The caller decides whether to stage a draft or persist it immediately. */
public final class ResolutionDialog {
    public interface Selection { void set(String resolution); }

    private ResolutionDialog() {}

    public static AlertDialog show(Context context, String current, Selection selection) {
        View form = LayoutInflater.from(context).inflate(R.layout.linkdesk_custom_resolution, null);
        EditText width = form.findViewById(R.id.linkdeskResolutionWidth);
        EditText height = form.findViewById(R.id.linkdeskResolutionHeight);
        width.setText(Integer.toString(PreferenceConfiguration.getWidthFromResolutionString(current)));
        height.setText(Integer.toString(PreferenceConfiguration.getHeightFromResolutionString(current)));
        AlertDialog dialog = new AlertDialog.Builder(context)
                .setTitle(R.string.linkdesk_settings_custom_resolution)
                .setView(form)
                .setNegativeButton(android.R.string.cancel, null)
                .setPositiveButton(android.R.string.ok, null)
                .create();
        dialog.show();
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(button -> {
            int w = dimension(width.getText().toString(), 320);
            int h = dimension(height.getText().toString(), 240);
            if (w == 0 || h == 0) {
                EditText invalid = w == 0 ? width : height;
                invalid.requestFocus();
                invalid.setError(context.getString(R.string.linkdesk_settings_resolution_error));
                return;
            }
            String value = w + "x" + h;
            if (!value.equals(current)) selection.set(value);
            dialog.dismiss();
        });
        return dialog;
    }

    static int dimension(String entry, int minimum) {
        try {
            int pixels = Integer.parseInt(entry.trim());
            return pixels >= minimum && pixels <= 4096 && pixels % 2 == 0 ? pixels : 0;
        } catch (NumberFormatException invalid) {
            return 0;
        }
    }
}
