package com.limelight.grid;

import android.view.LayoutInflater;
import android.view.View;
import android.view.ViewGroup;
import android.widget.ImageView;
import android.widget.ProgressBar;
import android.widget.TextView;

import com.limelight.PcView;
import com.limelight.R;
import com.limelight.nvstream.http.PairingManager;

import java.util.ArrayList;
import java.util.Comparator;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;

public class PcGridAdapter extends GenericGridAdapter<PcView.ComputerObject> {
    private static final int ONLINE = 0;
    private static final int CHECKING = 1;
    private static final int OFFLINE = 2;
    private static final int[] HEADINGS = {
            R.string.linkdesk_device_group_online, R.string.linkdesk_device_group_checking,
            R.string.linkdesk_device_group_offline
    };
    private final PcView activity;
    private final int[] groupCounts = new int[HEADINGS.length];
    private final boolean[] expanded = {true, true, true};
    private final ArrayList<Integer> rows = new ArrayList<>();

    public PcGridAdapter(PcView activity) {
        super(activity, R.layout.pc_grid_item);
        this.activity = activity;
    }

    public List<PcView.ComputerObject> computers() {
        return Collections.unmodifiableList(itemList);
    }

    public void expandGroups() {
        Arrays.fill(expanded, true);
        notifyDataSetChanged();
    }

    public void addComputer(PcView.ComputerObject computer) {
        itemList.add(computer);
    }

    private int groupFor(PcView.ComputerObject computer) {
        int status = activity.deviceStatus(computer.details);
        if (status == R.string.linkdesk_pc_status_online || status == R.string.linkdesk_pc_status_pair) return ONLINE;
        if (status == R.string.linkdesk_pc_status_checking || status == R.string.linkdesk_direct_searching ||
                status == R.string.linkdesk_direct_checking_udp) return CHECKING;
        return OFFLINE;
    }

    @Override
    public void notifyDataSetChanged() {
        itemList.sort(Comparator.comparingInt(this::groupFor)
                .thenComparing(computer -> computer.details.name, String.CASE_INSENSITIVE_ORDER));
        Arrays.fill(groupCounts, 0);
        for (PcView.ComputerObject computer : itemList) groupCounts[groupFor(computer)]++;
        rows.clear();
        for (int group = 0, index = 0; group < groupCounts.length; group++) {
            int count = groupCounts[group];
            if (count == 0) continue;
            rows.add(-group - 1);
            if (expanded[group]) {
                for (int end = index + count; index < end; index++) rows.add(index);
            } else {
                index += count;
            }
        }
        super.notifyDataSetChanged();
    }

    @Override
    public int getCount() {
        return rows.size();
    }

    @Override
    public PcView.ComputerObject getItem(int position) {
        int index = rows.get(position);
        return index >= 0 ? itemList.get(index) : null;
    }

    @Override
    public int getViewTypeCount() {
        return 2;
    }

    @Override
    public int getItemViewType(int position) {
        return rows.get(position) < 0 ? 1 : 0;
    }

    public void toggleGroup(int position) {
        int group = -rows.get(position) - 1;
        expanded[group] = !expanded[group];
        notifyDataSetChanged();
    }

    @Override
    public View getView(int position, View convertView, ViewGroup parent) {
        int index = rows.get(position);
        if (index >= 0) return super.getView(index, convertView, parent);

        int group = -index - 1;
        TextView heading = convertView == null ? (TextView) LayoutInflater.from(activity)
                .inflate(R.layout.linkdesk_device_section, parent, false) : (TextView) convertView;
        heading.setText(activity.getString(HEADINGS[group], groupCounts[group])
                + (expanded[group] ? "  ⌃" : "  ⌄"));
        if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.R) {
            heading.setStateDescription(activity.getString(expanded[group]
                    ? R.string.linkdesk_group_expanded : R.string.linkdesk_group_collapsed));
        }
        return heading;
    }

    public boolean removeComputer(PcView.ComputerObject computer) {
        return itemList.remove(computer);
    }

    @Override
    public void populateView(View parentView, ImageView imgView, ProgressBar prgView, TextView txtView, ImageView overlayView, PcView.ComputerObject obj) {
        imgView.setImageResource(R.drawable.linkdesk_desktop_banner);
        int status = activity.deviceStatus(obj.details);
        int group = groupFor(obj);
        boolean online = group == ONLINE;
        boolean checking = group == CHECKING;
        imgView.setAlpha(online ? 1.0f : 0.53f);
        prgView.setVisibility(checking ? View.VISIBLE : View.GONE);
        txtView.setText(obj.details.name);
        txtView.setTextColor(activity.getResources().getColor(online ? R.color.linkdesk_text : R.color.linkdesk_muted));
        parentView.findViewById(R.id.linkdeskOnlineBadge).setVisibility(online ? View.VISIBLE : View.GONE);
        TextView state = parentView.findViewById(R.id.linkdeskPcStatus);
        state.setText(status);
        state.setVisibility(checking ? View.VISIBLE : View.GONE);

        boolean unpaired = obj.details.pairState != PairingManager.PairState.PAIRED;
        overlayView.setImageResource(unpaired ? R.drawable.ic_lock : R.drawable.linkdesk_monitor);
        overlayView.setVisibility(checking ? View.GONE : View.VISIBLE);
        overlayView.setAlpha(online ? 1.0f : 0.6f);
        parentView.findViewById(R.id.linkdeskDeviceCard).setContentDescription(
                activity.getString(R.string.linkdesk_device_accessibility, obj.details.name, activity.getString(status)));
    }
}
