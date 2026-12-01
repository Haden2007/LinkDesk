package com.limelight.utils;

import android.app.Activity;
import android.app.AlertDialog;
import android.graphics.Typeface;
import android.os.Build;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import com.limelight.R;

public final class LinkDeskGuide {
    private LinkDeskGuide() {}

    public static void show(Activity activity) {
        int spacing = Math.round(16 * activity.getResources().getDisplayMetrics().density);
        LinearLayout sections = new LinearLayout(activity);
        sections.setOrientation(LinearLayout.VERTICAL);
        sections.setPadding(spacing, spacing / 2, spacing, spacing / 2);
        addSection(activity, sections, spacing, R.string.linkdesk_guide_host_title, R.string.linkdesk_guide_host);
        addSection(activity, sections, spacing, R.string.linkdesk_guide_pc_title, R.string.linkdesk_guide_pc);
        addSection(activity, sections, spacing, R.string.linkdesk_guide_phone_title, R.string.linkdesk_guide_phone);
        addSection(activity, sections, spacing, R.string.linkdesk_guide_wan_title, R.string.linkdesk_guide_wan);
        ScrollView scroll = new ScrollView(activity);
        scroll.addView(sections);
        new AlertDialog.Builder(activity)
                .setTitle(R.string.linkdesk_getting_started)
                .setView(scroll)
                .setPositiveButton(android.R.string.ok, null)
                .show();
    }

    private static void addSection(Activity activity, LinearLayout sections, int spacing, int title, int body) {
        TextView heading = new TextView(activity);
        heading.setText(title);
        heading.setTextSize(16);
        heading.setTypeface(Typeface.DEFAULT, Typeface.BOLD);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) heading.setAccessibilityHeading(true);
        sections.addView(heading);
        TextView description = new TextView(activity);
        description.setText(body);
        description.setTextSize(14);
        description.setPadding(0, spacing / 3, 0, spacing);
        sections.addView(description);
    }
}
