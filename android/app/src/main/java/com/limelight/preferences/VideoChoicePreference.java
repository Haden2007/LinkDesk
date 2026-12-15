package com.limelight.preferences;

import android.content.Context;
import android.preference.ListPreference;
import android.util.AttributeSet;
import android.view.View;
import android.widget.TextView;

import com.limelight.R;

public class VideoChoicePreference extends ListPreference {
    public VideoChoicePreference(Context context, AttributeSet attrs) {
        super(context, attrs);
    }

    @Override
    protected void onBindView(View view) {
        super.onBindView(view);
        TextView value = view.findViewById(R.id.linkdeskPreferenceValue);
        CharSequence label = getEntry();
        if (getValue() != null) {
            if (PreferenceConfiguration.RESOLUTION_PREF_STRING.equals(getKey())) {
                label = getValue().replace('x', '×');
            } else if (PreferenceConfiguration.FPS_PREF_STRING.equals(getKey())) {
                label = getValue() + " " + getContext().getString(R.string.fps_suffix_fps);
            } else {
                label = switch (getValue()) {
                    case "forceav1" -> "AV1";
                    case "forceh265" -> "HEVC";
                    case "neverh265" -> "H.264";
                    default -> label;
                };
            }
        }
        value.setText(label);
    }
}
