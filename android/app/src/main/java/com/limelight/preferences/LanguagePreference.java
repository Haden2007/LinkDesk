package com.limelight.preferences;

import android.app.AlertDialog;
import android.app.Activity;
import android.app.LocaleManager;
import android.content.Context;
import android.os.Build;
import android.os.LocaleList;
import android.preference.ListPreference;
import android.util.AttributeSet;

import com.limelight.R;

public class LanguagePreference extends ListPreference {
    public LanguagePreference(Context context, AttributeSet attrs, int defStyleAttr, int defStyleRes) {
        super(context, attrs, defStyleAttr, defStyleRes);
    }

    public LanguagePreference(Context context, AttributeSet attrs, int defStyleAttr) {
        super(context, attrs, defStyleAttr);
    }

    public LanguagePreference(Context context, AttributeSet attrs) {
        super(context, attrs);
    }

    public LanguagePreference(Context context) {
        super(context);
    }

    @Override
    protected void onClick() {
        if (getContext() instanceof Activity activity) {
            showPicker(activity, activity::onBackPressed);
        } else {
            super.onClick();
        }
    }

    public static void showPicker(Activity activity, Runnable applyLegacyChange) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            showSystemPicker(activity);
            return;
        }
        String current = PreferenceConfiguration.readPreferences(activity).language;
        String[] values = activity.getResources().getStringArray(R.array.linkdesk_language_values);
        new AlertDialog.Builder(activity)
                .setTitle(R.string.linkdesk_interface_language)
                .setSingleChoiceItems(R.array.linkdesk_language_names, selectedIndex(current), (dialog, index) -> {
                    dialog.dismiss();
                    if (!current.equals(values[index])) {
                        PreferenceConfiguration.setLanguage(activity, values[index]);
                        applyLegacyChange.run();
                    }
                })
                .setNegativeButton(android.R.string.cancel, null)
                .show();
    }

    @android.annotation.TargetApi(Build.VERSION_CODES.TIRAMISU)
    private static void showSystemPicker(Activity activity) {
        LocaleManager manager = activity.getSystemService(LocaleManager.class);
        LocaleList current = manager.getApplicationLocales();
        String tag = current.isEmpty() ? PreferenceConfiguration.DEFAULT_LANGUAGE : current.get(0).toLanguageTag();
        String[] values = activity.getResources().getStringArray(R.array.linkdesk_language_values);
        new AlertDialog.Builder(activity)
                .setTitle(R.string.linkdesk_interface_language)
                .setSingleChoiceItems(R.array.linkdesk_language_names, selectedIndex(tag), (dialog, index) -> {
                    LocaleList chosen = index == 0 ? LocaleList.getEmptyLocaleList()
                            : LocaleList.forLanguageTags(values[index]);
                    dialog.dismiss();
                    if (!current.equals(chosen)) manager.setApplicationLocales(chosen);
                })
                .setNegativeButton(android.R.string.cancel, null)
                .show();
    }

    private static int selectedIndex(String tag) {
        if (tag.equals(PreferenceConfiguration.DEFAULT_LANGUAGE)) return 0;
        if (tag.equals("en") || tag.startsWith("en-")) return 1;
        if (tag.equals("zh-CN") || tag.startsWith("zh-Hans")) return 2;
        return -1;
    }
}
