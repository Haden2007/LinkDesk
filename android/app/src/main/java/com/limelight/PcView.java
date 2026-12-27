package com.limelight;

import java.io.FileNotFoundException;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.net.UnknownHostException;
import java.nio.charset.StandardCharsets;

import com.limelight.binding.PlatformBinding;
import com.limelight.binding.crypto.AndroidCryptoProvider;
import com.limelight.computers.ComputerManagerListener;
import com.limelight.computers.ComputerManagerService;
import com.limelight.grid.PcGridAdapter;
import com.limelight.grid.assets.DiskAssetLoader;
import com.limelight.nvstream.http.ComputerDetails;
import com.limelight.nvstream.http.NvApp;
import com.limelight.nvstream.http.NvHTTP;
import com.limelight.nvstream.http.PairingManager;
import com.limelight.nvstream.http.PairingManager.PairState;
import com.limelight.nvstream.wol.WakeOnLanSender;
import com.limelight.preferences.AddComputerManually;
import com.limelight.preferences.GlPreferences;
import com.limelight.preferences.LanguagePreference;
import com.limelight.preferences.PreferenceConfiguration;
import com.limelight.preferences.StreamSettings;
import com.limelight.ui.AdapterFragment;
import com.limelight.ui.AdapterFragmentCallbacks;
import com.limelight.utils.Dialog;
import com.limelight.utils.HelpLauncher;
import com.limelight.utils.LinkDeskRelay;
import com.limelight.utils.LinkDeskDirect;
import com.limelight.utils.LinkDeskFiles;
import com.limelight.utils.LinkDeskGuide;
import com.limelight.utils.ServerHelper;
import com.limelight.utils.ShortcutHelper;
import com.limelight.utils.UiHelper;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.ActivityManager;
import android.app.Service;
import android.content.ComponentName;
import android.content.Intent;
import android.content.ServiceConnection;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.Insets;
import android.graphics.drawable.ColorDrawable;
import android.net.ConnectivityManager;
import android.net.Network;
import android.opengl.GLSurfaceView;
import android.os.Build;
import android.os.Bundle;
import android.os.IBinder;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.preference.PreferenceManager;
import android.view.ContextMenu;
import android.view.Gravity;
import android.view.Menu;
import android.view.MenuItem;
import android.view.View;
import android.view.Window;
import android.view.WindowInsets;
import android.view.WindowManager;
import android.view.ContextMenu.ContextMenuInfo;
import android.view.View.OnClickListener;
import android.widget.AbsListView;
import android.widget.AdapterView;
import android.widget.AdapterView.OnItemClickListener;
import android.widget.ArrayAdapter;
import android.widget.ImageButton;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.TextView;
import android.widget.Toast;
import android.widget.AdapterView.AdapterContextMenuInfo;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import org.xmlpull.v1.XmlPullParserException;

import java.util.ArrayList;
import java.util.List;
import java.util.Objects;
import java.security.cert.X509Certificate;

import javax.microedition.khronos.egl.EGLConfig;
import javax.microedition.khronos.opengles.GL10;

public class PcView extends Activity implements AdapterFragmentCallbacks {
    private View noPcFoundLayout;
    private PcGridAdapter pcGridAdapter;
    private ShortcutHelper shortcutHelper;
    private ComputerManagerService.ComputerManagerBinder managerBinder;
    private ComputerDetails detailComputer;
    private boolean openingDesktop, pairingInProgress;
    private boolean openingRelay;
    private boolean openingDirect;
    private String restoringDirectUuid;
    private enum DirectAction { DESKTOP, WATCH_DESKTOP, APPS, FILES }
    private String pendingDirectUuid;
    private DirectAction pendingDirectAction;
    private int probingFixedRevision = -1;
    private final FixedPresence presence = new FixedPresence();
    private long nearbyUntil;
    private final Runnable hideNearby = this::hideNearbyRows;
    private void hideNearbyRows() {
        nearbyUntil = 0;
        if (managerBinder != null) managerBinder.requestNearby(0);
        if (pcGridAdapter == null) return;
        for (ComputerObject row : new ArrayList<>(pcGridAdapter.computers())) {
            if (!knownComputer(row.details)) pcGridAdapter.removeComputer(row);
        }
        pcGridAdapter.notifyDataSetChanged();
        if (pcGridAdapter.getCount() == 0) noPcFoundLayout.setVisibility(View.VISIBLE);
    }
    private static java.lang.ref.WeakReference<PcView> streamOwner = new java.lang.ref.WeakReference<>(null);
    private String launchedUuid;
    private Intent suspendedDesktop;
    private volatile int resumeGeneration;
    private android.app.ProgressDialog resumeProgress;
    private final Runnable resumeTimeout = () -> finishRestore(null);
    private boolean fixedChildActive;
    private boolean fixedGameLaunched;
    private static final int REQUEST_SCAN = 7351;
    private String pendingScan;
    private InvitationRequest<X509Certificate> userInvitation;
    private InvitationRequest<X509Certificate> invitationLaunch;
    private android.app.ProgressDialog invitationProgress;
    private final InvitationRequest.Session invitationSession = new InvitationRequest.Session() {
        @Override public boolean foreground() { return resumed && inForeground && !isFinishing() && !isDestroyed(); }
        @Override public int network() { return directNetworkRevision; }
        @Override public long now() { return SystemClock.elapsedRealtime(); }
        @Override public long tunnel(String code) { return LinkDeskDirect.tunnel(code); }
    };
    private static final int REQUEST_FIXED_CHILD = 7350;
    private static final String RECENT_COMPUTERS = "linkdesk_recent_computers";
    private static final int MAX_RECENT_COMPUTERS = 8;
    private String directStatusUuid;
    private int directStatusMessage;
    private long directFailureAt;
    private LinkDeskFiles directFiles;
    private final Handler directHandler = new Handler(Looper.getMainLooper());
    private Network directNetwork;
    private volatile int directNetworkRevision;
    private static final long RECENT_DIRECT_FAILURE_MS = 75_000;
    private final Runnable refreshDirectNetwork = this::refreshDirectNetworkState;
    private final Runnable directRefresh = new Runnable() {
        @Override public void run() {
            if (!inForeground) return;
            refreshDirectNetworkState();
            directHandler.postDelayed(this, presence.retrySoon() ? 1000 : 5000);
        }
    };
    private boolean freezeUpdates, runningPolling, completeOnCreateCalled;
    private volatile boolean inForeground, resumed;
    private final ServiceConnection serviceConnection = new ServiceConnection() {
        public void onServiceConnected(ComponentName className, IBinder binder) {
            final ComputerManagerService.ComputerManagerBinder localBinder =
                    ((ComputerManagerService.ComputerManagerBinder)binder);

            // Wait in a separate thread to avoid stalling the UI
            new Thread() {
                @Override
                public void run() {
                    // Wait for the binder to be ready
                    localBinder.waitForReady();

                    // Now make the binder visible
                    managerBinder = localBinder;

                    // Start updates
                    startComputerUpdates();
                    runOnUiThread(refreshDirectNetwork);

                    // Force a keypair to be generated early to avoid discovery delays
                    new AndroidCryptoProvider(PcView.this).getClientCertificate();
                }
            }.start();
        }

        public void onServiceDisconnected(ComponentName className) {
            managerBinder = null;
        }
    };

    @Override
    public void onConfigurationChanged(Configuration newConfig) {
        super.onConfigurationChanged(newConfig);

        // Only reinitialize views if completeOnCreate() was called
        // before this callback. If it was not, completeOnCreate() will
        // handle initializing views with the config change accounted for.
        // This is not prone to races because both callbacks are invoked
        // in the main thread.
        if (completeOnCreateCalled) {
            // Reinitialize views just in case orientation changed
            initializeViews();
        }
    }

    private final static int PAIR_ID = 2;
    private final static int UNPAIR_ID = 3;
    private final static int WOL_ID = 4;
    private final static int DELETE_ID = 5;
    private final static int RESUME_ID = 6;
    private final static int QUIT_ID = 7;
    private final static int VIEW_DETAILS_ID = 8;
    private final static int FULL_APP_LIST_ID = 9;
    private final static int TEST_NETWORK_ID = 10;
    private final static int GAMESTREAM_EOL_ID = 11;

    private static final int[] DIRECTORY_TABS = {
            R.id.linkdeskDevicesTab, R.id.linkdeskAssistanceTab, R.id.linkdeskProfileTab
    };
    private static final int[] DIRECTORY_PAGES = {
            R.id.linkdeskDevicesPage, R.id.linkdeskAssistancePage, R.id.linkdeskProfilePage
    };
    private int selectedDirectoryTab;

    private void initializeViews() {
        setContentView(R.layout.activity_pc_view);

        UiHelper.notifyNewRootView(this);

        // Allow floating expanded PiP overlays while browsing PCs
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            setShouldDockBigOverlays(false);
        }

        // Set default preferences if we've never been run
        PreferenceManager.setDefaultValues(this, R.xml.preferences, false);

        // Setup the list view
        Button settingsButton = findViewById(R.id.settingsButton);
        ImageButton addComputerButton = findViewById(R.id.manuallyAddPc);
        Button helpButton = findViewById(R.id.helpButton);

        settingsButton.setOnClickListener(new OnClickListener() {
            @Override
            public void onClick(View v) {
                startActivity(new Intent(PcView.this, StreamSettings.class));
            }
        });
        addComputerButton.setOnClickListener(v -> showAddComputerSheet());
        findViewById(R.id.linkdeskEmptyAdd).setOnClickListener(v -> addComputerButton.performClick());
        configureDirectoryTabs();
        findViewById(R.id.linkdeskLanguage).setOnClickListener(v -> LanguagePreference.showPicker(this, this::recreate));
        findViewById(R.id.linkdeskDetailBack).setOnClickListener(v -> closeDeviceDetails());
        findViewById(R.id.linkdeskHeroAction).setOnClickListener(v -> requestDesktop(false));
        findViewById(R.id.linkdeskDetailViewOnly).setOnClickListener(v -> requestDesktop(true));
        findViewById(R.id.linkdeskDetailTalk).setOnClickListener(v -> {
            ComputerDetails pc = detailComputer;
            if (pc != null) openTalk(savedDirectInvitation(pc), pc.name);
        });
        findViewById(R.id.linkdeskDetailApps).setOnClickListener(v -> {
            ComputerDetails selected = detailComputer;
            if (selected == null || selected.pairState != PairState.PAIRED) return;
            if (!needsDirectReconnect(selected)) {
                performDirectAction(DirectAction.APPS, selected);
            } else {
                String invitation = savedDirectInvitation(selected);
                if (invitation != null) openDirectAction(selected, invitation, DirectAction.APPS);
            }
        });
        findViewById(R.id.linkdeskDetailWake).setOnClickListener(v -> {
            if (detailComputer != null) doWakeOnLan(detailComputer);
        });
        directFiles = new LinkDeskFiles(this, this::updateDeviceDetails);
        findViewById(R.id.linkdeskDetailFiles).setOnClickListener(v -> {
            ComputerDetails selected = detailComputer;
            if (selected == null) return;
            openFileTransfer(selected);
        });
        configureDirectoryInsets();
        if (detailComputer != null) showDeviceDetails(detailComputer);
        helpButton.setOnClickListener(v -> LinkDeskGuide.show(this));

        getFragmentManager().beginTransaction()
            .replace(R.id.pcFragmentContainer, new AdapterFragment())
            .commitAllowingStateLoss();

        noPcFoundLayout = findViewById(R.id.no_pc_found_layout);
        if (pcGridAdapter.getCount() == 0) {
            noPcFoundLayout.setVisibility(View.VISIBLE);
        }
        else {
            noPcFoundLayout.setVisibility(View.INVISIBLE);
        }
        pcGridAdapter.notifyDataSetChanged();
    }

    private void configureDirectoryTabs() {
        for (int i = 0; i < DIRECTORY_TABS.length; i++) {
            int tab = i;
            findViewById(DIRECTORY_TABS[i]).setOnClickListener(v -> selectDirectoryTab(tab));
        }
        selectDirectoryTab(selectedDirectoryTab);
        findViewById(R.id.linkdeskSearchDevices).setOnClickListener(v -> {
            pcGridAdapter.expandGroups();
            nearbyUntil = SystemClock.elapsedRealtime() + 15000;
            presence.refresh();
            directHandler.removeCallbacks(hideNearby);
            directHandler.postDelayed(hideNearby, 15000);
            stopComputerUpdates(false);
            startComputerUpdates();
            refreshDirectNetworkState();
            Toast.makeText(this, R.string.linkdesk_search_started, Toast.LENGTH_SHORT).show();
        });
        findViewById(R.id.linkdeskRemoteNetworks).setOnClickListener(v -> selectDirectoryTab(1));

        EditText code = findViewById(R.id.linkdeskAssistanceCode);
        View connect = findViewById(R.id.linkdeskAssistanceConnect);
        View relay = findViewById(R.id.linkdeskAssistanceRelay);
        relay.setVisibility(LinkDeskRelay.isAvailable(this) ? View.VISIBLE : View.GONE);
        relay.setOnClickListener(v -> showRelayDialog());
        findViewById(R.id.linkdeskRecentConnections).setOnClickListener(v -> showComputerPicker(true));
        findViewById(R.id.linkdeskAssistanceFiles).setOnClickListener(v -> showComputerPicker(false));
        findViewById(R.id.linkdeskAssistanceScan).setOnClickListener(v -> scanInvitation());
        findViewById(R.id.linkdeskAssistanceTalk).setOnClickListener(v -> {
            String fixed = InvitationScanner.invitation(code.getText().toString().trim());
            if (!LinkDeskDirect.isPersistentInvitation(fixed)) {
                code.setError(getString(R.string.linkdesk_talk_fixed_required));
                return;
            }
            hideConnectionKeyboard(code);
            code.clearFocus();
            if (openTalk(fixed, null)) code.getText().clear();
        });
        bindConnectionInput(code, connect, () -> { });
    }

    private boolean openTalk(String fixed, String name) {
        if (!LinkDeskDirect.isAvailable() || !LinkDeskDirect.isPersistentInvitation(fixed)
                || !LinkDeskDirect.isInvitation(fixed)) {
            Toast.makeText(this, R.string.linkdesk_talk_fixed_required, Toast.LENGTH_SHORT).show();
            return false;
        }
        if (!inForeground || openingDirect || openingRelay || pairingInProgress || openingDesktop ||
                (directFiles != null && directFiles.isBusy()) || Game.hasActiveFixedStream()) {
            Toast.makeText(this, R.string.linkdesk_scan_busy, Toast.LENGTH_SHORT).show();
            return false;
        }
        VoiceCallActivity.open(this, fixed, name);
        return true;
    }

    private void bindConnectionInput(EditText code, View connect, Runnable onSubmit) {
        connect.setOnClickListener(v -> connectByAddressOrInvitation(code, onSubmit));
        code.setOnEditorActionListener((view, action, event) -> {
            if (action != android.view.inputmethod.EditorInfo.IME_ACTION_GO) return false;
            connect.performClick();
            return true;
        });
    }

    private android.app.Dialog createConnectionSheet(int title) {
        android.app.Dialog sheet = new android.app.Dialog(this);
        sheet.requestWindowFeature(Window.FEATURE_NO_TITLE);
        sheet.setContentView(R.layout.linkdesk_connection_sheet);
        sheet.setCanceledOnTouchOutside(true);
        ((TextView) sheet.findViewById(R.id.linkdeskSheetTitle)).setText(title);
        sheet.findViewById(R.id.linkdeskSheetClose).setOnClickListener(view -> sheet.dismiss());
        Window window = sheet.getWindow();
        window.setBackgroundDrawable(new ColorDrawable(Color.TRANSPARENT));
        window.setGravity(Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL);
        window.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE |
                WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_HIDDEN);
        return sheet;
    }

    private void showConnectionSheet(android.app.Dialog sheet) {
        sheet.show();
        int width = findViewById(android.R.id.content).getWidth();
        int maxWidth = Math.round(560 * getResources().getDisplayMetrics().density);
        sheet.getWindow().setLayout(Math.min(width, maxWidth), WindowManager.LayoutParams.WRAP_CONTENT);
    }

    private void scanInvitation() {
        if (pairingInProgress || openingDirect || openingRelay) {
            Toast.makeText(this, R.string.linkdesk_scan_busy, Toast.LENGTH_SHORT).show();
            return;
        }
        startActivityForResult(new Intent(this, InvitationScanner.class), REQUEST_SCAN);
    }

    private void showAddComputerSheet() {
        android.app.Dialog sheet = createConnectionSheet(R.string.linkdesk_connect_computer);
        sheet.findViewById(R.id.linkdeskSheetEntry).setVisibility(View.VISIBLE);
        sheet.findViewById(R.id.linkdeskSheetScan).setOnClickListener(v -> {
            sheet.dismiss();
            scanInvitation();
        });
        bindConnectionInput(sheet.findViewById(R.id.linkdeskAddAddress),
                sheet.findViewById(R.id.linkdeskAddConfirm), sheet::dismiss);
        showConnectionSheet(sheet);
    }

    private List<String> recentComputerIds() {
        List<String> ids = new ArrayList<>();
        try {
            JSONArray stored = new JSONArray(getPreferences(MODE_PRIVATE).getString(RECENT_COMPUTERS, "[]"));
            for (int i = 0; i < Math.min(MAX_RECENT_COMPUTERS, stored.length()); i++) {
                ids.add(stored.getString(i));
            }
        } catch (JSONException ignored) {
            // A damaged history entry does not affect pairings or device discovery.
        }
        return ids;
    }

    private void rememberComputer(String uuid) {
        List<String> ids = recentComputerIds();
        ids.remove(uuid);
        ids.add(0, uuid);
        getPreferences(MODE_PRIVATE).edit().putString(RECENT_COMPUTERS,
                new JSONArray(ids.subList(0, Math.min(ids.size(), MAX_RECENT_COMPUTERS))).toString()).apply();
    }

    private void showComputerPicker(boolean recent) {
        android.app.Dialog sheet = createConnectionSheet(recent ? R.string.linkdesk_recent_connections
                : R.string.linkdesk_choose_file_device);
        List<ComputerDetails> computers = new ArrayList<>();
        if (recent) {
            ComputerManagerService.ComputerManagerBinder binder = managerBinder;
            if (binder != null) {
                for (String uuid : recentComputerIds()) {
                    ComputerDetails computer = binder.getComputer(uuid);
                    if (computer != null) computers.add(computer);
                }
            }
        } else {
            for (ComputerObject computer : pcGridAdapter.computers()) {
                if (canTransferFiles(computer.details)) computers.add(computer.details);
            }
        }
        if (computers.isEmpty()) {
            TextView empty = sheet.findViewById(R.id.linkdeskSheetEmpty);
            empty.setText(recent ? R.string.linkdesk_no_recent_connections : R.string.linkdesk_no_file_devices);
            empty.setVisibility(View.VISIBLE);
        } else {
            ListView list = sheet.findViewById(R.id.linkdeskSheetDevices);
            List<String> names = new ArrayList<>();
            for (ComputerDetails computer : computers) names.add(computer.name);
            list.setAdapter(new ArrayAdapter<>(this, android.R.layout.simple_list_item_1, names));
            list.setVisibility(View.VISIBLE);
            list.setOnItemClickListener((parent, view, position, id) -> {
                ComputerDetails computer = computers.get(position);
                sheet.dismiss();
                showDeviceDetails(computer);
                if (!recent) openFileTransfer(computer);
            });
        }
        showConnectionSheet(sheet);
    }

    private void selectDirectoryTab(int tab) {
        if (selectedDirectoryTab == 1 && tab != 1) {
            EditText code = findViewById(R.id.linkdeskAssistanceCode);
            hideConnectionKeyboard(code);
            code.clearFocus();
        }
        selectedDirectoryTab = tab;
        for (int i = 0; i < DIRECTORY_TABS.length; i++) {
            findViewById(DIRECTORY_TABS[i]).setSelected(i == tab);
            findViewById(DIRECTORY_PAGES[i]).setVisibility(i == tab ? View.VISIBLE : View.GONE);
        }
    }

    private void connectByAddressOrInvitation(EditText code, Runnable onSubmit) {
        String value = code.getText().toString().trim();
        if (value.isEmpty()) {
            code.setError(getString(R.string.linkdesk_partner_code_hint));
            return;
        }
        boolean direct = InvitationScanner.looksLikeInvitation(value);
        if (direct && (InvitationScanner.invitation(value) == null || !LinkDeskDirect.isAvailable())) {
            code.setError(getString(value.regionMatches(true, 0, "LD-I1-", 0, 6)
                    ? R.string.linkdesk_iroh_unsupported : R.string.linkdesk_direct_code_invalid));
            return;
        }
        if (managerBinder == null || openingDirect || pairingInProgress || openingRelay || openingDesktop ||
                (directFiles != null && directFiles.isBusy()) || Game.hasActiveFixedStream()) {
            Toast.makeText(this, R.string.linkdesk_scan_busy, Toast.LENGTH_SHORT).show();
            return;
        }
        hideConnectionKeyboard(code);
        code.clearFocus();
        onSubmit.run();
        if (direct) {
            openUserInvitation(value, InvitationRequest.Origin.PASTE);
        } else {
            startActivity(new Intent(this, AddComputerManually.class)
                    .putExtra(AddComputerManually.EXTRA_ADDRESS, value));
        }
    }

    private void hideConnectionKeyboard(EditText code) {
        android.view.inputmethod.InputMethodManager keyboard =
                (android.view.inputmethod.InputMethodManager) getSystemService(INPUT_METHOD_SERVICE);
        keyboard.hideSoftInputFromWindow(code.getWindowToken(), 0);
    }

    private void refreshDirectNetworkState() {
        if (!inForeground || resumeProgress != null) return;
        if (fixedGameLaunched && !Game.hasActiveFixedStream()) {
            fixedGameLaunched = false;
            releaseIdleFixedConnection();
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
            ConnectivityManager manager = getSystemService(ConnectivityManager.class);
            Network active = manager.getActiveNetwork();
            if (!Objects.equals(active, directNetwork)) {
                directNetwork = active;
                directNetworkRevision++;
                presence.reset();
                setDirectStatus(null, 0);
            }
        }
        // Activity results arrive before onResume. Give a deliberate scan priority
        // over saved-device discovery once the service and network state are ready.
        if (pendingScan != null) {
            if (managerBinder == null || openingDirect || pairingInProgress || openingRelay) return;
            String invitation = pendingScan;
            pendingScan = null;
            if (LinkDeskDirect.isAvailable()) openUserInvitation(invitation, InvitationRequest.Origin.SCAN);
            else Toast.makeText(this, R.string.linkdesk_direct_code_invalid, Toast.LENGTH_LONG).show();
            return;
        }
        restoreDirect();
    }

    private void restoreDirect() {
        ComputerManagerService.ComputerManagerBinder binder = managerBinder;
        if (!inForeground || binder == null || openingDirect || openingRelay || pairingInProgress ||
                !LinkDeskDirect.isAvailable() || LinkDeskDirect.isConnected() ||
                probingFixedRevision == directNetworkRevision) return;
        List<String> peers = LinkDeskDirect.savedPeers(this);
        if (peers.isEmpty()) return;
        String selected = detailComputer == null ? null : detailComputer.uuid;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N && directNetwork == null) {
            setDirectStatus(peers.contains(selected) ? selected : peers.get(0), R.string.linkdesk_direct_no_network);
            return;
        }
        List<String> fixed = new ArrayList<>();
        for (String uuid : peers) {
            ComputerDetails saved = binder.getComputer(uuid);
            String invitation = savedDirectInvitation(saved);
            if (LinkDeskDirect.isPersistentInvitation(invitation)) {
                fixed.add(uuid);
            } else if (invitation != null && peers.size() == 1) {
                // Preserve the legacy single-PC reconnect flow. Never take
                // the one live tunnel away from a different selected PC.
                openDirect(invitation, saved);
                return;
            }
        }
        String uuid = presence.next(fixed, selected, SystemClock.elapsedRealtime());
        if (uuid != null) {
            String invitation = LinkDeskDirect.savedCode(this, uuid);
            if (LinkDeskDirect.isPersistentInvitation(invitation)) probeFixedPresence(uuid, invitation);
        }
    }

    private void probeFixedPresence(String uuid, String invitation) {
        int revision = directNetworkRevision;
        if (probingFixedRevision == revision) return;
        probingFixedRevision = revision;
        new Thread(() -> {
            int result = LinkDeskDirect.probeFixedInvitation(invitation);
            runOnUiThread(() -> {
                if (probingFixedRevision == revision) probingFixedRevision = -1;
                if (!inForeground || isFinishing() || isDestroyed() || openingDirect ||
                        directNetworkRevision != revision || LinkDeskDirect.isConnected()) return;
                if (!invitation.equals(LinkDeskDirect.savedCode(this, uuid))) return;
                boolean changed = presence.report(uuid, result, SystemClock.elapsedRealtime());
                if (result > 0 && uuid.equals(directStatusUuid) && !hasRecentDirectFailure(uuid)) {
                    setDirectStatus(null, 0);
                } else if (changed) {
                    pcGridAdapter.notifyDataSetChanged();
                    updateDeviceDetails();
                }
                // Discover another due peer without waiting for the 5 s UI
                // refresh. Only one probe runs at a time on this network.
                if (LinkDeskDirect.savedPeers(this).size() > 1) directHandler.postDelayed(refreshDirectNetwork, 100);
            });
        }, "LinkDesk fixed device discovery").start();
    }

    private String savedDirectInvitation(ComputerDetails computer) {
        if (computer == null || managerBinder == null || !LinkDeskDirect.isAvailable() || computer.serverCert == null ||
                (openingDirect && !computer.uuid.equals(restoringDirectUuid))) return null;
        String invitation = LinkDeskDirect.savedCode(this, computer.uuid);
        return LinkDeskDirect.isInvitation(invitation) ? invitation : null;
    }

    private static boolean needsDirectReconnect(ComputerDetails computer) {
        return computer.state != ComputerDetails.State.ONLINE ||
                (computer.activeAddress != null && LinkDeskDirect.ADDRESS.equals(computer.activeAddress.address) &&
                        LinkDeskDirect.codeFor(computer.uuid) == null);
    }

    private static boolean hasDirectConnection(ComputerDetails computer) {
        return computer.activeAddress != null && LinkDeskDirect.ADDRESS.equals(computer.activeAddress.address) &&
                LinkDeskDirect.codeFor(computer.uuid) != null;
    }

    private boolean canTransferFiles(ComputerDetails computer) {
        return hasDirectConnection(computer) || LinkDeskDirect.isPersistentInvitation(savedDirectInvitation(computer));
    }

    private void openFileTransfer(ComputerDetails computer) {
        if (hasDirectConnection(computer)) {
            performDirectAction(DirectAction.FILES, computer);
            return;
        }
        String invitation = savedDirectInvitation(computer);
        if (invitation != null) openDirectAction(computer, invitation, DirectAction.FILES);
    }

    private void requestDesktop(boolean watchOnly) {
        ComputerDetails selected = detailComputer;
        if (selected == null || openingDesktop || pairingInProgress || pendingDirectAction != null) return;
        if (needsDirectReconnect(selected)) {
            // Cached computers may not have a live pairState before UDP reconnects.
            // The direct action still verifies the saved certificate, UUID and pair state.
            String invitation = savedDirectInvitation(selected);
            if (invitation != null) {
                openDirectAction(selected, invitation, watchOnly ? DirectAction.WATCH_DESKTOP : DirectAction.DESKTOP);
            } else if (!watchOnly && selected.state == ComputerDetails.State.OFFLINE && selected.macAddress != null) {
                doWakeOnLan(selected);
            }
        } else if (selected.pairState != PairState.PAIRED) {
            if (!watchOnly) doPair(selected);
        }
        else doOpenDesktop(selected, watchOnly);
    }

    private void openDirectAction(ComputerDetails computer, String invitation, DirectAction action) {
        if (pairingInProgress || openingRelay || openingDesktop || directFiles.isBusy() ||
                fixedChildActive || Game.hasActiveFixedStream()) return;
        if (openingDirect && !computer.uuid.equals(restoringDirectUuid)) return;
        pendingDirectUuid = computer.uuid;
        pendingDirectAction = action;
        if (!openingDirect) openDirect(invitation, computer);
        updateDeviceDetails();
    }

    private void performDirectAction(DirectAction action, ComputerDetails computer) {
        switch (action) {
            case DESKTOP, WATCH_DESKTOP -> doOpenDesktop(computer, action == DirectAction.WATCH_DESKTOP);
            case APPS -> doAppList(computer, false, false);
            case FILES -> directFiles.show(computer.uuid);
        }
    }

    private boolean hasRecentDirectFailure(String uuid) {
        return uuid.equals(directStatusUuid) && directFailureAt != 0 &&
                SystemClock.elapsedRealtime() - directFailureAt < RECENT_DIRECT_FAILURE_MS;
    }

    private void setDirectStatus(String uuid, int message) {
        directFailureAt = message == R.string.linkdesk_direct_udp_failed ||
                message == R.string.linkdesk_direct_secure_failed ? SystemClock.elapsedRealtime() : 0;
        if (Objects.equals(uuid, directStatusUuid) && message == directStatusMessage) return;
        directStatusUuid = uuid;
        directStatusMessage = message;
        pcGridAdapter.notifyDataSetChanged();
        updateDeviceDetails();
    }

    private void openUserInvitation(String supplied, InvitationRequest.Origin origin) {
        InvitationRequest<X509Certificate> request = InvitationRequest.fromGesture(origin, supplied, invitationSession);
        if (request == null || openingDirect || openingRelay || pairingInProgress || openingDesktop ||
                managerBinder == null || (directFiles != null && directFiles.isBusy()) || Game.hasActiveFixedStream()) return;
        userInvitation = request;
        invitationProgress = android.app.ProgressDialog.show(this, null, getString(R.string.linkdesk_invitation_connecting),
                true, true, dialog -> cancelUserInvitation());
        directHandler.postDelayed(invitationTimeout, InvitationRequest.TIMEOUT_MS);
        openDirect(request.invitation(), null, request);
    }

    private final Runnable invitationTimeout = () -> {
        if (userInvitation == null) return;
        cancelUserInvitation();
        if (inForeground) Toast.makeText(this, R.string.linkdesk_direct_failed, Toast.LENGTH_SHORT).show();
    };

    private void dismissInvitationProgress() {
        directHandler.removeCallbacks(invitationTimeout);
        if (invitationProgress != null) invitationProgress.dismiss();
        invitationProgress = null;
    }

    private void cancelUserInvitation() {
        if (userInvitation == null) return;
        userInvitation.cancel();
        LinkDeskDirect.stopInvitation(userInvitation.invitation(), userInvitation.tunnel());
        dismissInvitationProgress();
    }

    // Only called for explicit scan/paste requests after the direct bridge
    // authenticated the invitation. Ordinary IP discovery never enters here.
    private ComputerDetails authenticateInvitation(InvitationRequest<X509Certificate> request,
                                                   ComputerManagerService.ComputerManagerBinder binder,
                                                   ComputerDetails.AddressTuple address)
            throws IOException, XmlPullParserException {
        if (!request.live()) throw new IOException("Invitation closed");
        NvHTTP client = new NvHTTP(address, 0, binder.getUniqueId(), null,
                PlatformBinding.getCryptoProvider(getApplicationContext()));
        String info = client.getServerInfo(true);
        ComputerDetails announced = client.getComputerDetails(info);
        X509Certificate certificate = binder.directCertificate(announced.uuid);
        InvitationRequest.Step step = request.inspect(announced.uuid, certificate,
                LinkDeskDirect.savedCode(this, announced.uuid) != null,
                LinkDeskDirect.savedOwner(this, request.invitation()), announced.pairState == PairState.PAIRED);
        if (step == InvitationRequest.Step.REJECT) throw new IOException("Unexpected direct identity");
        if (step == InvitationRequest.Step.PAIR_NEW) {
            PairingManager pairing = client.getPairingManager();
            if (!request.live() || pairing.pair(info, "0000") != PairState.PAIRED) {
                throw new IOException("Invitation pairing failed");
            }
            certificate = pairing.getPairedCert();
        }
        if (certificate == null || !request.live()) throw new IOException("Missing desktop proof");
        ComputerDetails verified = verifyDirectDesktop(address, binder, certificate, announced.uuid);
        if (!request.acceptProof(verified.uuid, certificate, verified.pairState == PairState.PAIRED)) {
            throw new IOException("Invitation expired");
        }
        return verified;
    }

    private ComputerDetails verifyDirectDesktop(ComputerDetails.AddressTuple address,
                                                 ComputerManagerService.ComputerManagerBinder binder,
                                                 X509Certificate certificate, String uuid)
            throws IOException, XmlPullParserException {
        NvHTTP pinned = new NvHTTP(address, 0, binder.getUniqueId(), certificate,
                PlatformBinding.getCryptoProvider(getApplicationContext()));
        ComputerDetails result = pinned.getAuthenticatedComputerDetails();
        if (!uuid.equals(result.uuid) || result.pairState != PairState.PAIRED) {
            throw new IOException("Saved desktop could not be authenticated");
        }
        result.activeAddress = address;
        result.manualAddress = address;
        result.serverCert = certificate;
        return result;
    }

    // Saved-device retries get the verify-only path even when the user
    // explicitly clicked a device card. They can never start a new pairing.
    private void openDirect(String invitation, ComputerDetails expected) {
        if (expected == null || expected.serverCert == null) return;
        openDirect(invitation, expected, null);
    }

    private void openDirect(String invitation, ComputerDetails expected, InvitationRequest<X509Certificate> request) {
        ComputerManagerService.ComputerManagerBinder binder = managerBinder;
        if (binder == null || openingDirect || (request == null) == (expected == null)) return;
        openingDirect = true;
        restoringDirectUuid = expected == null ? null : expected.uuid;
        int networkRevision = directNetworkRevision;
        boolean userSelected = request != null || expected.uuid.equals(pendingDirectUuid);
        if (expected != null && !hasRecentDirectFailure(expected.uuid) &&
                (!expected.uuid.equals(directStatusUuid) || directStatusMessage != R.string.linkdesk_direct_no_offer)) {
            setDirectStatus(expected.uuid, R.string.linkdesk_direct_searching);
        }
        new Thread(() -> {
            ComputerDetails.AddressTuple address =
                    new ComputerDetails.AddressTuple(LinkDeskDirect.ADDRESS, NvHTTP.DEFAULT_HTTP_PORT);
            ComputerDetails verified = null;
            boolean networkChanged = false;
            long connectedTunnel = 0;
            int errorMessage = R.string.linkdesk_direct_failed;
            try {
                if (!invitation.equals(LinkDeskDirect.currentCode())) {
                    if (LinkDeskDirect.isConnected() && userSelected) LinkDeskDirect.disconnectAndWait();
                    LinkDeskDirect.connect(invitation, () -> request != null ? request.current() :
                            directNetworkRevision == networkRevision, () -> {
                        if (expected == null) return;
                        runOnUiThread(() -> {
                            if (!isFinishing() && !isDestroyed() && directNetworkRevision == networkRevision &&
                                    expected.uuid.equals(restoringDirectUuid) && !hasRecentDirectFailure(expected.uuid)) {
                                setDirectStatus(expected.uuid, R.string.linkdesk_direct_checking_udp);
                            }
                        });
                    }, () -> runOnUiThread(() -> {
                        if (!inForeground || directNetworkRevision != networkRevision) return;
                        if (request != null && userInvitation == request && invitationProgress != null) {
                            invitationProgress.setMessage(getString(R.string.linkdesk_fallback_connecting));
                        } else if (expected != null && expected.uuid.equals(restoringDirectUuid)) {
                            setDirectStatus(expected.uuid, R.string.linkdesk_fallback_connecting);
                        }
                    }));
                }
                errorMessage = R.string.linkdesk_direct_secure_failed;
                connectedTunnel = LinkDeskDirect.tunnel(invitation);
                if (connectedTunnel == 0) throw new IOException("Direct connection closed");
                if (request != null) {
                    request.attach(connectedTunnel);
                    verified = authenticateInvitation(request, binder, address);
                } else {
                    verified = verifyDirectDesktop(address, binder, expected.serverCert, expected.uuid);
                }
            } catch (InterruptedException error) {
                Thread.currentThread().interrupt();
            } catch (LinkDeskDirect.NetworkChangedException error) {
                networkChanged = true;
            } catch (LinkDeskDirect.ConnectionException error) {
                errorMessage = error.messageId;
            } catch (IOException | XmlPullParserException | IllegalArgumentException | IndexOutOfBoundsException error) {
                // Never expose the invitation, endpoint or certificate.
            }
            ComputerDetails computer = verified;
            long tunnel = connectedTunnel;
            boolean retryOnCurrentNetwork = networkChanged && request == null;
            int failureMessage = errorMessage;
            runOnUiThread(() -> {
                openingDirect = false;
                restoringDirectUuid = null;
                boolean current = inForeground && !isFinishing() && !isDestroyed() && binder == managerBinder &&
                        directNetworkRevision == networkRevision;
                if (request != null) {
                    current = current && request == userInvitation && request.current();
                    userInvitation = null;
                    dismissInvitationProgress();
                }
                if (retryOnCurrentNetwork && inForeground && !isFinishing() && !isDestroyed()) {
                    if (isShowingDevice(expected) && expected.uuid.equals(pendingDirectUuid)) {
                        openDirect(invitation, expected);
                    } else {
                        pendingDirectUuid = null;
                        pendingDirectAction = null;
                        restoreDirect();
                    }
                    return;
                }
                DirectAction action = expected != null && expected.uuid.equals(pendingDirectUuid) ? pendingDirectAction : null;
                pendingDirectUuid = null;
                pendingDirectAction = null;
                // Commit only after checking the current UI request, selected
                // PC, certificate and connection. A stale callback saves nothing.
                boolean success = current && computer != null && (request != null
                        ? request.ready(computer.uuid, computer.serverCert)
                        : invitation.equals(LinkDeskDirect.savedCode(this, expected.uuid)) &&
                                expected.serverCert != null && expected.serverCert.equals(computer.serverCert)) &&
                        LinkDeskDirect.bindPeer(invitation, computer.uuid, tunnel) && binder.addVerifiedDirect(computer);
                if (!success) LinkDeskDirect.stopInvitation(invitation, tunnel);
                if (!current) return;
                if (expected != null) {
                    if (success) {
                        setDirectStatus(null, 0);
                    } else if (failureMessage != R.string.linkdesk_direct_no_offer || !hasRecentDirectFailure(expected.uuid)) {
                        setDirectStatus(expected.uuid, failureMessage);
                    }
                    if (isShowingDevice(expected)) {
                        if (success) detailComputer = computer;
                        updateDeviceDetails();
                        if (action != null) {
                            if (success) performDirectAction(action, computer);
                            else Toast.makeText(this, failureMessage, Toast.LENGTH_LONG).show();
                        }
                    } else if (success && detailComputer == null) {
                        releaseIdleFixedConnection();
                    }
                    return;
                }
                if (success) {
                    LinkDeskDirect.remember(this, computer.uuid, invitation);
                    EditText code = findViewById(R.id.linkdeskAssistanceCode);
                    if (invitation.equals(code.getText().toString().trim())) code.setText(null);
                    setDirectStatus(null, 0);
                    showDeviceDetails(computer);
                    invitationLaunch = request;
                    doOpenDesktop(computer, false, request);
                } else {
                    Toast.makeText(this, failureMessage, Toast.LENGTH_LONG).show();
                }
            });
        }, "LinkDesk direct connection").start();
    }

    private void showRelayDialog() {
        LinearLayout fields = new LinearLayout(this);
        fields.setOrientation(LinearLayout.VERTICAL);
        int inset = (int) (24 * getResources().getDisplayMetrics().density);
        fields.setPadding(inset, 0, inset, 0);
        EditText code = new EditText(this);
        code.setSingleLine();
        code.setHint(R.string.linkdesk_connection_code);
        fields.addView(code);
        TextView hint = new TextView(this);
        hint.setText(R.string.linkdesk_relay_first_setup);
        fields.addView(hint);
        EditText enrollment = new EditText(this);
        enrollment.setHint(R.string.linkdesk_relay_enrollment);
        enrollment.setMaxLines(4);
        File stored = new File(getNoBackupFilesDir(), "linkdesk-relay-enrollment.json");
        try (FileInputStream stream = new FileInputStream(stored)) {
            if (stored.length() <= 65536) {
                byte[] bytes = new byte[(int) stored.length()];
                new java.io.DataInputStream(stream).readFully(bytes);
                enrollment.setText(new String(bytes, StandardCharsets.UTF_8));
            }
        } catch (IOException ignored) {
            // A new installation has no saved relay enrollment.
        }
        Button editEnrollment = new Button(this, null, android.R.attr.borderlessButtonStyle);
        editEnrollment.setText(R.string.linkdesk_relay_edit_settings);
        editEnrollment.setAllCaps(false);
        if (enrollment.length() > 0) {
            enrollment.setVisibility(View.GONE);
            hint.setVisibility(View.GONE);
        } else {
            editEnrollment.setVisibility(View.GONE);
        }
        editEnrollment.setOnClickListener(v -> {
            boolean hidden = enrollment.getVisibility() != View.VISIBLE;
            enrollment.setVisibility(hidden ? View.VISIBLE : View.GONE);
            hint.setVisibility(hidden ? View.VISIBLE : View.GONE);
        });
        fields.addView(editEnrollment);
        fields.addView(enrollment);
        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(R.string.linkdesk_enter_connection_code)
                .setView(fields)
                .setNegativeButton(android.R.string.cancel, null)
                .setPositiveButton(R.string.linkdesk_relay_connect, null)
                .create();
        dialog.setOnShowListener(ignored -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
            String ticket = code.getText().toString().trim();
            if (!ticket.matches("(?i)ld-[a-f0-9]{48}")) {
                code.setError(getString(R.string.linkdesk_relay_code_invalid));
                return;
            }
            String config = enrollment.getText().toString();
            if (config.trim().isEmpty()) {
                enrollment.setError(getString(R.string.linkdesk_relay_settings_required));
                return;
            }
            if (managerBinder == null || openingRelay) {
                Toast.makeText(this, R.string.linkdesk_relay_opening, Toast.LENGTH_SHORT).show();
                return;
            }
            dialog.dismiss();
            openRelay(ticket, config, stored);
        }));
        dialog.show();
    }

    private void openRelay(String code, String enrollment, File stored) {
        ComputerManagerService.ComputerManagerBinder binder = managerBinder;
        if (binder == null || openingRelay) return;
        openingRelay = true;
        Toast.makeText(this, R.string.linkdesk_relay_opening, Toast.LENGTH_SHORT).show();
        new Thread(() -> {
            ComputerDetails computer = new ComputerDetails();
            boolean connected = false;
            try {
                LinkDeskRelay.start(getApplicationContext(), code, new JSONObject(enrollment));
                computer.manualAddress = new ComputerDetails.AddressTuple(LinkDeskRelay.ADDRESS, NvHTTP.DEFAULT_HTTP_PORT);
                connected = binder.addComputerBlocking(computer);
                if (connected) {
                    try (FileOutputStream stream = new FileOutputStream(stored)) {
                        stream.write(enrollment.getBytes(StandardCharsets.UTF_8));
                    } catch (IOException ignored) {
                        // The current connection may continue without persisted enrollment.
                    }
                }
            } catch (InterruptedException error) {
                Thread.currentThread().interrupt();
            } catch (IllegalArgumentException | IOException | JSONException ignored) {
                // Show the localized connection error without printing credentials.
            }
            if (!connected) LinkDeskRelay.stop();
            boolean success = connected;
            runOnUiThread(() -> {
                openingRelay = false;
                if (isFinishing() || isDestroyed()) return;
                if (success) showDeviceDetails(computer);
                else Toast.makeText(this, R.string.linkdesk_relay_failed, Toast.LENGTH_LONG).show();
            });
        }, "LinkDesk relay connection").start();
    }

    private void configureDirectoryInsets() {
        View decor = getWindow().getDecorView();
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            decor.setSystemUiVisibility(decor.getSystemUiVisibility() | View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR);
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            decor.setSystemUiVisibility(decor.getSystemUiVisibility() | View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR);
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q &&
                (getResources().getConfiguration().uiMode & Configuration.UI_MODE_TYPE_MASK) != Configuration.UI_MODE_TYPE_TELEVISION) {
            View root = findViewById(android.R.id.content);
            root.setOnApplyWindowInsetsListener((view, insets) -> {
                Insets bars = Build.VERSION.SDK_INT >= Build.VERSION_CODES.R
                        ? insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout())
                        : insets.getSystemWindowInsets();
                view.setPadding(bars.left, bars.top, bars.right, bars.bottom);
                return insets;
            });
            root.requestApplyInsets();
        }
    }

    public int deviceStatus(ComputerDetails computer) {
        boolean reconnect = needsDirectReconnect(computer);
        if (reconnect && computer.uuid.equals(directStatusUuid)) return directStatusMessage;
        if (reconnect && presence.online(computer.uuid, SystemClock.elapsedRealtime())) {
            return R.string.linkdesk_pc_status_online;
        }
        if (computer.state == ComputerDetails.State.UNKNOWN) return R.string.linkdesk_pc_status_checking;
        if (reconnect) return R.string.linkdesk_pc_status_offline;
        return computer.pairState == PairState.PAIRED ? R.string.linkdesk_pc_status_online : R.string.linkdesk_pc_status_pair;
    }

    private void showDeviceDetails(ComputerDetails computer) {
        if (!computer.uuid.equals(pendingDirectUuid)) {
            pendingDirectUuid = null;
            pendingDirectAction = null;
        }
        detailComputer = computer;
        findViewById(R.id.linkdeskDirectory).setVisibility(View.GONE);
        findViewById(R.id.linkdeskDeviceDetail).setVisibility(View.VISIBLE);
        updateDeviceDetails();
    }

    private void closeDeviceDetails() {
        if (invitationLaunch != null) invitationLaunch.cancel();
        invitationLaunch = null;
        pendingDirectUuid = null;
        pendingDirectAction = null;
        detailComputer = null;
        findViewById(R.id.linkdeskDeviceDetail).setVisibility(View.GONE);
        findViewById(R.id.linkdeskDirectory).setVisibility(View.VISIBLE);
        releaseIdleFixedConnection();
    }

    private void releaseIdleFixedConnection() {
        if (openingDirect || pairingInProgress || fixedChildActive || fixedGameLaunched || Game.hasActiveFixedStream() ||
                (directFiles != null && directFiles.isBusy()) ||
                !LinkDeskDirect.isPersistentInvitation(LinkDeskDirect.currentCode())) return;
        LinkDeskDirect.stop();
        presence.refresh();
        setDirectStatus(null, 0);
        pcGridAdapter.notifyDataSetChanged();
        updateDeviceDetails();
    }

    private void openRemoteActivity(Intent intent, ComputerDetails computer) {
        if (hasDirectConnection(computer) && LinkDeskDirect.isPersistentInvitation(LinkDeskDirect.currentCode())) {
            fixedChildActive = true;
            startActivityForResult(intent, REQUEST_FIXED_CHILD);
        } else {
            startActivity(intent);
        }
    }

    private void startRemoteStream(NvApp app, ComputerDetails computer,
                                   ComputerManagerService.ComputerManagerBinder binder, boolean watchOnly) {
        rememberComputer(computer.uuid);
        fixedGameLaunched = hasDirectConnection(computer) &&
                LinkDeskDirect.isPersistentInvitation(LinkDeskDirect.currentCode());
        launchedUuid = computer.uuid;
        streamOwner = new java.lang.ref.WeakReference<>(this);
        ServerHelper.doStart(this, app, computer, binder, watchOnly);
    }

    // The ticket lives only on the original activity. No preferences or
    // saved instance state can trigger remote control after a cold launch.
    static void suspendDesktop(Game game, boolean viewOnly, boolean muted) {
        PcView owner = streamOwner.get();
        Intent previous = game.getIntent();
        if (!game.canRestoreRoute() || owner == null || owner.isDestroyed() || owner.isFinishing() || owner.inForeground ||
                owner.getTaskId() != game.getTaskId() || owner.launchedUuid == null ||
                !owner.launchedUuid.equals(previous.getStringExtra(Game.EXTRA_PC_UUID)) ||
                previous.getByteArrayExtra(Game.EXTRA_SERVER_CERT) == null) return;
        android.util.Log.i("LinkDeskResume", "Desktop suspended");
        owner.suspendedDesktop = new Intent(previous)
                .putExtra(Game.EXTRA_RESUME_VIEW_ONLY, viewOnly)
                .putExtra(Game.EXTRA_RESUME_MUTED, muted);
        streamOwner.clear();
    }

    private void finishRestore(Intent launch) {
        if (resumeProgress == null) return;
        resumeGeneration++;
        directHandler.removeCallbacks(resumeTimeout);
        resumeProgress.dismiss();
        resumeProgress = null;
        if (!inForeground || isDestroyed() || isFinishing()) return;
        android.util.Log.i("LinkDeskResume", launch != null ? "Desktop authenticated" : "Returning to devices");
        if (launch != null) {
            fixedGameLaunched = LinkDeskDirect.ADDRESS.equals(launch.getStringExtra(Game.EXTRA_HOST)) &&
                    LinkDeskDirect.isPersistentInvitation(LinkDeskDirect.currentCode());
            launchedUuid = launch.getStringExtra(Game.EXTRA_PC_UUID);
            streamOwner = new java.lang.ref.WeakReference<>(this);
            startActivity(launch);
        } else {
            fixedGameLaunched = false;
            if (detailComputer != null) closeDeviceDetails();
            selectDirectoryTab(0);
            releaseIdleFixedConnection();
            startComputerUpdates();
            refreshDirectNetworkState();
        }
    }

    private boolean restoreDesktop() {
        Intent launch = suspendedDesktop;
        suspendedDesktop = null;
        launchedUuid = null;
        ComputerManagerService.ComputerManagerBinder binder = managerBinder;
        if (launch == null || binder == null || openingDirect || pairingInProgress) return false;
        String uuid = launch.getStringExtra(Game.EXTRA_PC_UUID);
        ComputerDetails saved = binder.getComputer(uuid);
        if (saved == null || saved.serverCert == null) return false;
        final java.security.cert.X509Certificate pin = saved.serverCert;
        try {
            if (!java.util.Arrays.equals(pin.getEncoded(), launch.getByteArrayExtra(Game.EXTRA_SERVER_CERT))) return false;
        } catch (java.security.cert.CertificateEncodingException invalid) { return false; }
        final boolean direct = LinkDeskDirect.ADDRESS.equals(launch.getStringExtra(Game.EXTRA_HOST));
        String invitation = direct ? savedDirectInvitation(saved) : null;
        if (direct && invitation == null) return false;
        android.util.Log.i("LinkDeskResume", "Checking paired desktop");
        final int generation = ++resumeGeneration;
        final long discoveryDeadline = SystemClock.elapsedRealtime() + 8000;
        final java.util.concurrent.atomic.AtomicLong until = new java.util.concurrent.atomic.AtomicLong(discoveryDeadline);
        resumeProgress = android.app.ProgressDialog.show(this, null, getString(R.string.linkdesk_restoring_desktop),
                true, true, dialog -> finishRestore(null));
        directHandler.postDelayed(resumeTimeout, 8000);
        new Thread(() -> {
            boolean ready = false;
            // The directory can report a different interface while we are in
            // the background. Prefer the endpoint that actually streamed.
            boolean original = true;
            try {
                while (resumeGeneration == generation && SystemClock.elapsedRealtime() < until.get()) {
                    ComputerDetails latest = binder.getComputer(uuid);
                    if (latest == null || !pin.equals(latest.serverCert)) break;
                    ComputerDetails.AddressTuple address = latest.activeAddress;
                    int https = latest.httpsPort;
                    try {
                        if (direct) {
                            if (!invitation.equals(LinkDeskDirect.savedCode(this, uuid))) break;
                            if (!invitation.equals(LinkDeskDirect.currentCode())) {
                                if (LinkDeskDirect.isConnected()) break;
                                LinkDeskDirect.connect(invitation, () -> generation == resumeGeneration &&
                                        SystemClock.elapsedRealtime() < until.get(), () -> {
                                    // Extend only an authenticated live offer. Keep the short
                                    // discovery timeout for offline devices.
                                    long now = SystemClock.elapsedRealtime();
                                    long wait = LinkDeskDirect.fallbackEnabled(this) ? 16_000 : 3500;
                                    if (now >= discoveryDeadline || now + wait <= discoveryDeadline ||
                                            !until.compareAndSet(discoveryDeadline, now + wait)) return;
                                    directHandler.post(() -> {
                                        if (generation != resumeGeneration || resumeProgress == null) return;
                                        directHandler.removeCallbacks(resumeTimeout);
                                        directHandler.postDelayed(resumeTimeout,
                                                Math.max(0L, until.get() - SystemClock.elapsedRealtime()));
                                    });
                                }, () -> {
                                    long now = SystemClock.elapsedRealtime();
                                    if (generation != resumeGeneration || now >= until.get()) return;
                                    until.set(now + 30_000);
                                    directHandler.post(() -> {
                                        if (generation != resumeGeneration || resumeProgress == null) return;
                                        resumeProgress.setMessage(getString(R.string.linkdesk_fallback_connecting));
                                        directHandler.removeCallbacks(resumeTimeout);
                                        directHandler.postDelayed(resumeTimeout, Math.max(0L, until.get() - SystemClock.elapsedRealtime()));
                                    });
                                });
                            }
                            address = new ComputerDetails.AddressTuple(LinkDeskDirect.ADDRESS, NvHTTP.DEFAULT_HTTP_PORT);
                            https = launch.getIntExtra(Game.EXTRA_HTTPS_PORT, 0);
                        } else if (original || address == null || LinkDeskDirect.ADDRESS.equals(address.address)) {
                            original = false;
                            address = new ComputerDetails.AddressTuple(launch.getStringExtra(Game.EXTRA_HOST),
                                    launch.getIntExtra(Game.EXTRA_PORT, NvHTTP.DEFAULT_HTTP_PORT));
                            https = launch.getIntExtra(Game.EXTRA_HTTPS_PORT, 0);
                        }
                        long tunnel = direct ? LinkDeskDirect.tunnel(invitation) : 0;
                        NvHTTP http = new NvHTTP(address, https, binder.getUniqueId(), pin,
                                PlatformBinding.getCryptoProvider(getApplicationContext()));
                        ComputerDetails found = http.getAuthenticatedComputerDetails(direct ? 850 : 1800);
                        if (!uuid.equals(found.uuid) || found.pairState != PairState.PAIRED ||
                                (found.runningGameId != 0 && found.runningGameId != launch.getIntExtra(Game.EXTRA_APP_ID, -1))) break;
                        if (direct && !LinkDeskDirect.bindPeer(invitation, uuid, tunnel)) break;
                        if (!address.address.equals(launch.getStringExtra(Game.EXTRA_HOST)) ||
                                address.port != launch.getIntExtra(Game.EXTRA_PORT, NvHTTP.DEFAULT_HTTP_PORT)) {
                            launch.putExtra(Game.EXTRA_HOST, address.address).putExtra(Game.EXTRA_PORT, address.port)
                                    .putExtra(Game.EXTRA_HTTPS_PORT, found.httpsPort);
                        }
                        ready = true;
                        break;
                    } catch (IOException unavailable) {
                        if (generation != resumeGeneration) break;
                        if (direct && invitation.equals(LinkDeskDirect.currentCode())) LinkDeskDirect.disconnectAndWait();
                        Thread.sleep(250);
                    }
                }
            } catch (InterruptedException interrupted) {
                Thread.currentThread().interrupt();
            } catch (Exception invalid) {
                // Never downgrade a failed pinned check to discovery or pairing.
            }
            final boolean verified = ready;
            runOnUiThread(() -> {
                if (generation != resumeGeneration) return;
                ComputerDetails current = binder.getComputer(uuid);
                finishRestore(verified && current != null && pin.equals(current.serverCert) &&
                        SystemClock.elapsedRealtime() < until.get() ? launch : null);
            });
        }, "LinkDesk resume paired desktop").start();
        return true;
    }

    @Override
    public void onBackPressed() {
        if (detailComputer != null) closeDeviceDetails();
        else if (selectedDirectoryTab != 0) selectDirectoryTab(0);
        else super.onBackPressed();
    }

    private void updateDeviceDetails() {
        ComputerDetails computer = detailComputer;
        if (computer == null) return;
        TextView name = findViewById(R.id.linkdeskDetailName);
        TextView status = findViewById(R.id.linkdeskDetailStatus);
        Button hero = findViewById(R.id.linkdeskHeroAction);
        name.setText(computer.name);
        boolean online = !needsDirectReconnect(computer);
        int statusText = deviceStatus(computer);
        status.setText(statusText);
        boolean paired = computer.pairState == PairState.PAIRED;
        boolean canWake = computer.state == ComputerDetails.State.OFFLINE && computer.macAddress != null;
        String savedInvitation = savedDirectInvitation(computer);
        boolean reconnect = !online && savedInvitation != null;
        boolean launchingAfterDirect = computer.uuid.equals(pendingDirectUuid);
        hero.setText(launchingAfterDirect ? R.string.linkdesk_direct_opening :
                openingDesktop ? R.string.linkdesk_desktop_loading : online
                ? (paired ? R.string.linkdesk_open_desktop : R.string.linkdesk_pair)
                : (reconnect ? (statusText == R.string.linkdesk_pc_status_online ? R.string.linkdesk_open_desktop
                        : R.string.linkdesk_reconnect_desktop) : canWake ? R.string.linkdesk_wake : statusText));
        boolean idle = !launchingAfterDirect && !openingDesktop && !pairingInProgress;
        hero.setEnabled(idle && (online || reconnect || canWake));
        View watch = findViewById(R.id.linkdeskDetailViewOnly);
        watch.setVisibility(paired || reconnect ? View.VISIBLE : View.GONE);
        watch.setEnabled(idle && ((online && paired) || reconnect));
        View talk = findViewById(R.id.linkdeskDetailTalk);
        talk.setVisibility(LinkDeskDirect.isPersistentInvitation(savedInvitation) ? View.VISIBLE : View.GONE);
        talk.setEnabled(idle && !openingDirect && !openingRelay);
        findViewById(R.id.linkdeskDetailApps).setEnabled(idle && paired && (online || reconnect));
        findViewById(R.id.linkdeskDetailWake).setEnabled(canWake);
        View files = findViewById(R.id.linkdeskDetailFiles);
        boolean canUseFiles = canTransferFiles(computer);
        files.setVisibility(canUseFiles ? View.VISIBLE : View.GONE);
        files.setEnabled(canUseFiles && idle && directFiles != null && !directFiles.isBusy());
    }

    private void doOpenDesktop(ComputerDetails computer, boolean watchOnly) {
        doOpenDesktop(computer, watchOnly, null);
    }

    private void doOpenDesktop(ComputerDetails computer, boolean watchOnly, InvitationRequest<X509Certificate> request) {
        ComputerManagerService.ComputerManagerBinder binder = managerBinder;
        if (binder == null || openingDesktop) return;
        openingDesktop = true;
        updateDeviceDetails();
        new Thread(() -> {
            NvApp desktop;
            try {
                NvHTTP connection = new NvHTTP(ServerHelper.getCurrentAddressFromComputer(computer),
                        computer.httpsPort, binder.getUniqueId(), computer.serverCert,
                        PlatformBinding.getCryptoProvider(PcView.this));
                desktop = connection.getAppByName("Desktop");
            } catch (IOException | XmlPullParserException error) {
                runOnUiThread(() -> {
                    finishDesktopLookup();
                    if (request == invitationLaunch) invitationLaunch = null;
                    if (isShowingDevice(computer) && (request == null || request.current())) {
                        Toast.makeText(this, request == null ? error.getLocalizedMessage() :
                                getString(R.string.linkdesk_direct_failed), Toast.LENGTH_LONG).show();
                    }
                });
                return;
            }
            runOnUiThread(() -> {
                finishDesktopLookup();
                if (request != null) {
                    if (invitationLaunch != request) return;
                    invitationLaunch = null;
                    if (binder != managerBinder || !isShowingDevice(computer) || !hasDirectConnection(detailComputer) ||
                            !request.ready(detailComputer.uuid, detailComputer.serverCert)) return;
                    if (detailComputer.runningGameId != 0 && desktop != null &&
                            detailComputer.runningGameId != desktop.getAppId()) {
                        Toast.makeText(this, R.string.linkdesk_invitation_busy, Toast.LENGTH_LONG).show();
                        return;
                    }
                }
                if (!isShowingDevice(computer)) return;
                if (desktop == null) {
                    Toast.makeText(this, R.string.linkdesk_desktop_missing, Toast.LENGTH_LONG).show();
                    // The apps list normally launches with controls enabled.
                    if (!watchOnly && request == null) performDirectAction(DirectAction.APPS, detailComputer);
                } else {
                    startRemoteStream(desktop, detailComputer, binder, watchOnly);
                }
            });
        }, "LinkDesk Desktop lookup").start();
    }

    private boolean isShowingDevice(ComputerDetails computer) {
        return !isFinishing() && !isDestroyed() && inForeground && detailComputer != null &&
                computer.uuid.equals(detailComputer.uuid);
    }

    private void finishDesktopLookup() {
        openingDesktop = false;
        if (!isFinishing() && !isDestroyed()) updateDeviceDetails();
    }

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        LinkDeskDirect.initialize(this);
        if (savedInstanceState != null) {
            selectedDirectoryTab = savedInstanceState.getInt("directoryTab", 0);
            fixedChildActive = savedInstanceState.getBoolean("fixedChildActive");
            fixedGameLaunched = savedInstanceState.getBoolean("fixedGameLaunched");
        }

        // Assume we're in the foreground when created to avoid a race
        // between binding to CMS and onResume()
        inForeground = true;

        // Create a GLSurfaceView to fetch GLRenderer unless we have
        // a cached result already.
        final GlPreferences glPrefs = GlPreferences.readPreferences(this);
        if (!glPrefs.savedFingerprint.equals(Build.FINGERPRINT) || glPrefs.glRenderer.isEmpty()) {
            GLSurfaceView surfaceView = new GLSurfaceView(this);
            surfaceView.setRenderer(new GLSurfaceView.Renderer() {
                @Override
                public void onSurfaceCreated(GL10 gl10, EGLConfig eglConfig) {
                    // Save the GLRenderer string so we don't need to do this next time
                    glPrefs.glRenderer = gl10.glGetString(GL10.GL_RENDERER);
                    glPrefs.savedFingerprint = Build.FINGERPRINT;
                    glPrefs.writePreferences();

                    LimeLog.info("Fetched GL Renderer: " + glPrefs.glRenderer);

                    runOnUiThread(new Runnable() {
                        @Override
                        public void run() {
                            completeOnCreate();
                        }
                    });
                }

                @Override
                public void onSurfaceChanged(GL10 gl10, int i, int i1) {
                }

                @Override
                public void onDrawFrame(GL10 gl10) {
                }
            });
            setContentView(surfaceView);
        }
        else {
            LimeLog.info("Cached GL Renderer: " + glPrefs.glRenderer);
            completeOnCreate();
        }
    }

    private void completeOnCreate() {
        completeOnCreateCalled = true;

        shortcutHelper = new ShortcutHelper(this);

        UiHelper.setLocale(this);

        // Bind to the computer manager service
        bindService(new Intent(PcView.this, ComputerManagerService.class), serviceConnection,
                Service.BIND_AUTO_CREATE);

        pcGridAdapter = new PcGridAdapter(this);

        initializeViews();
    }

    private void startComputerUpdates() {
        // Only allow polling to start if we're bound to CMS, polling is not already running,
        // and our activity is in the foreground.
        if (managerBinder != null && !runningPolling && inForeground) {
            freezeUpdates = false;
            managerBinder.requestNearby(nearbyUntil);
            managerBinder.startPolling(new ComputerManagerListener() {
                @Override
                public void notifyDefaultNetworkChanged() {
                    directHandler.removeCallbacks(refreshDirectNetwork);
                    directHandler.postDelayed(refreshDirectNetwork, 350);
                }

                @Override
                public void notifyComputerUpdated(final ComputerDetails details) {
                    if (!freezeUpdates) {
                        PcView.this.runOnUiThread(new Runnable() {
                            @Override
                            public void run() {
                                updateComputer(details);
                            }
                        });

                        // Add a launcher shortcut for this PC (off the main thread to prevent ANRs)
                        if (details.pairState == PairState.PAIRED) {
                            shortcutHelper.createAppViewShortcutForOnlineHost(details);
                        }
                    }
                }
            });
            runningPolling = true;
        }
    }

    private void stopComputerUpdates(boolean wait) {
        if (managerBinder != null) {
            if (!runningPolling) {
                return;
            }

            freezeUpdates = true;

            managerBinder.stopPolling();

            if (wait) {
                managerBinder.waitForPollingStopped();
            }

            runningPolling = false;
        }
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        if (requestCode == REQUEST_SCAN) {
            pendingScan = resultCode == RESULT_OK && data != null
                    ? InvitationScanner.invitation(data.getStringExtra(InvitationScanner.RESULT_CODE)) : null;
            return;
        }
        if (requestCode == REQUEST_FIXED_CHILD) {
            fixedChildActive = false;
            releaseIdleFixedConnection();
            return;
        }
        if (directFiles == null || !directFiles.onResult(requestCode, resultCode, data)) {
            super.onActivityResult(requestCode, resultCode, data);
        }
    }

    @Override
    protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        state.putInt("directoryTab", selectedDirectoryTab);
        state.putBoolean("fixedChildActive", fixedChildActive);
        state.putBoolean("fixedGameLaunched", fixedGameLaunched);
    }

    @Override
    public void onDestroy() {
        if (directFiles != null) directFiles.destroy();
        super.onDestroy();

        if (managerBinder != null) {
            unbindService(serviceConnection);
        }
    }

    @Override
    protected void onResume() {
        super.onResume();

        // Display a decoder crash notification if we've returned after a crash
        UiHelper.showDecoderCrashDialog(this);

        inForeground = true;
        resumed = true;
        presence.refresh();
        directHandler.removeCallbacks(directRefresh);
        directHandler.postDelayed(directRefresh, 1000);
        if (restoreDesktop()) return;
        if (detailComputer == null) releaseIdleFixedConnection();
        startComputerUpdates();
        refreshDirectNetworkState();
        if (fixedGameLaunched) directHandler.postDelayed(refreshDirectNetwork, 800);
    }

    @Override
    protected void onPause() {
        super.onPause();

        inForeground = false;
        resumed = false;
        pendingScan = null;
        cancelUserInvitation();
        if (invitationLaunch != null) invitationLaunch.cancel();
        invitationLaunch = null;
        directHandler.removeCallbacks(hideNearby);
        if (nearbyUntil != 0) hideNearby.run();
        directNetworkRevision++;
        finishRestore(null);
        releaseIdleFixedConnection();
        directHandler.removeCallbacks(refreshDirectNetwork);
        directHandler.removeCallbacks(directRefresh);
        stopComputerUpdates(false);
    }

    @Override
    protected void onStop() {
        super.onStop();

        Dialog.closeDialogs();
    }

    @Override
    public void onCreateContextMenu(ContextMenu menu, View v, ContextMenuInfo menuInfo) {
        AdapterContextMenuInfo info = (AdapterContextMenuInfo) menuInfo;
        ComputerObject computer = pcGridAdapter.getItem(info.position);
        if (computer == null) return;
        stopComputerUpdates(false);

        // Call superclass
        super.onCreateContextMenu(menu, v, menuInfo);
                
        // Add a header with PC status details
        menu.clearHeader();
        String headerTitle = computer.details.name + " - ";
        switch (computer.details.state)
        {
            case ONLINE:
                headerTitle += getResources().getString(R.string.pcview_menu_header_online);
                break;
            case OFFLINE:
                menu.setHeaderIcon(R.drawable.ic_pc_offline);
                headerTitle += getResources().getString(R.string.pcview_menu_header_offline);
                break;
            case UNKNOWN:
                headerTitle += getResources().getString(R.string.pcview_menu_header_unknown);
                break;
        }

        menu.setHeaderTitle(headerTitle);

        // Inflate the context menu
        if (computer.details.state == ComputerDetails.State.OFFLINE ||
            computer.details.state == ComputerDetails.State.UNKNOWN) {
            menu.add(Menu.NONE, WOL_ID, 1, getResources().getString(R.string.pcview_menu_send_wol));
            menu.add(Menu.NONE, GAMESTREAM_EOL_ID, 2, getResources().getString(R.string.pcview_menu_eol));
        }
        else if (computer.details.pairState != PairState.PAIRED) {
            menu.add(Menu.NONE, PAIR_ID, 1, getResources().getString(R.string.pcview_menu_pair_pc));
            if (computer.details.nvidiaServer) {
                menu.add(Menu.NONE, GAMESTREAM_EOL_ID, 2, getResources().getString(R.string.pcview_menu_eol));
            }
        }
        else {
            if (computer.details.runningGameId != 0) {
                menu.add(Menu.NONE, RESUME_ID, 1, getResources().getString(R.string.applist_menu_resume));
                menu.add(Menu.NONE, QUIT_ID, 2, getResources().getString(R.string.applist_menu_quit));
            }

            if (computer.details.nvidiaServer) {
                menu.add(Menu.NONE, GAMESTREAM_EOL_ID, 3, getResources().getString(R.string.pcview_menu_eol));
            }

            menu.add(Menu.NONE, FULL_APP_LIST_ID, 4, getResources().getString(R.string.pcview_menu_app_list));
        }

        menu.add(Menu.NONE, TEST_NETWORK_ID, 5, getResources().getString(R.string.pcview_menu_test_network));
        menu.add(Menu.NONE, DELETE_ID, 6, getResources().getString(R.string.pcview_menu_delete_pc));
        menu.add(Menu.NONE, VIEW_DETAILS_ID, 7,  getResources().getString(R.string.pcview_menu_details));
    }

    @Override
    public void onContextMenuClosed(Menu menu) {
        // For some reason, this gets called again _after_ onPause() is called on this activity.
        // startComputerUpdates() manages this and won't actual start polling until the activity
        // returns to the foreground.
        startComputerUpdates();
    }

    private void doPair(final ComputerDetails computer) {
        if (pairingInProgress) return;
        if (computer.state == ComputerDetails.State.OFFLINE || computer.activeAddress == null) {
            Toast.makeText(PcView.this, getResources().getString(R.string.pair_pc_offline), Toast.LENGTH_SHORT).show();
            return;
        }
        // A device card or context menu is not authority to re-pair an
        // untrusted desktop. The invitation path verifies it separately.
        if (LinkDeskDirect.ADDRESS.equals(computer.activeAddress.address)) {
            Toast.makeText(this, R.string.linkdesk_direct_secure_failed, Toast.LENGTH_LONG).show();
            return;
        }
        if (managerBinder == null) {
            Toast.makeText(PcView.this, getResources().getString(R.string.error_manager_not_running), Toast.LENGTH_LONG).show();
            return;
        }

        pairingInProgress = true;
        updateDeviceDetails();
        Toast.makeText(PcView.this, getResources().getString(R.string.pairing), Toast.LENGTH_SHORT).show();
        new Thread(new Runnable() {
            @Override
            public void run() {
                NvHTTP httpConn;
                String message;
                boolean success = false;
                try {
                    // Stop updates and wait while pairing
                    stopComputerUpdates(true);

                    ComputerDetails.AddressTuple target = ServerHelper.getCurrentAddressFromComputer(computer);
                    if (LinkDeskDirect.ADDRESS.equals(target.address)) {
                        throw new IOException(getString(R.string.linkdesk_direct_secure_failed));
                    }
                    httpConn = new NvHTTP(target,
                            computer.httpsPort, managerBinder.getUniqueId(), computer.serverCert,
                            PlatformBinding.getCryptoProvider(PcView.this));
                    if (httpConn.getPairState() == PairState.PAIRED) {
                        // Don't display any toast, but open the app list
                        message = null;
                        success = true;
                    }
                    else {
                        final String pinStr = PairingManager.generatePinString();
                        Dialog.displayDialog(PcView.this, getResources().getString(R.string.pair_pairing_title),
                                getResources().getString(R.string.pair_pairing_msg)+" "+pinStr+"\n\n"+
                                getResources().getString(R.string.pair_pairing_help), false);

                        PairingManager pm = httpConn.getPairingManager();

                        PairState pairState = pm.pair(httpConn.getServerInfo(true), pinStr);
                        if (pairState == PairState.PIN_WRONG) {
                            message = getResources().getString(R.string.pair_incorrect_pin);
                        }
                        else if (pairState == PairState.FAILED) {
                            if (computer.runningGameId != 0) {
                                message = getResources().getString(R.string.pair_pc_ingame);
                            }
                            else {
                                message = getResources().getString(R.string.pair_fail);
                            }
                        }
                        else if (pairState == PairState.ALREADY_IN_PROGRESS) {
                            message = getResources().getString(R.string.pair_already_in_progress);
                        }
                        else if (pairState == PairState.PAIRED) {
                            // Just navigate to the app view without displaying a toast
                            message = null;
                            success = true;

                            // Pin this certificate for later HTTPS use
                            ComputerDetails pairedComputer = managerBinder.getComputer(computer.uuid);
                            if (pairedComputer == null || !target.equals(pairedComputer.activeAddress)) {
                                success = false;
                                throw new IOException(getString(R.string.pair_pc_offline));
                            }
                            pairedComputer.serverCert = pm.getPairedCert();

                            // Invalidate reachability information after pairing to force
                            // a refresh before reading pair state again
                            managerBinder.invalidateStateForComputer(computer.uuid);
                        }
                        else {
                            // Should be no other values
                            message = null;
                        }
                    }
                } catch (UnknownHostException e) {
                    message = getResources().getString(R.string.error_unknown_host);
                } catch (FileNotFoundException e) {
                    message = getResources().getString(R.string.error_404);
                } catch (XmlPullParserException | IOException e) {
                    e.printStackTrace();
                    message = e.getMessage();
                }

                Dialog.closeDialogs();

                final String toastMessage = message;
                final boolean toastSuccess = success;
                runOnUiThread(new Runnable() {
                    @Override
                    public void run() {
                        pairingInProgress = false;
                        if (isFinishing() || isDestroyed()) return;
                        updateDeviceDetails();
                        if (toastMessage != null) {
                            Toast.makeText(PcView.this, toastMessage, Toast.LENGTH_LONG).show();
                        }

                        if (toastSuccess && detailComputer == null) {
                            // Open the app list after a successful pairing attempt
                            doAppList(computer, true, false);
                        }
                        else {
                            // Start polling again if we're still in the foreground
                            startComputerUpdates();
                        }
                    }
                });
            }
        }).start();
    }

    private void doWakeOnLan(final ComputerDetails computer) {
        if (computer.state == ComputerDetails.State.ONLINE) {
            Toast.makeText(PcView.this, getResources().getString(R.string.wol_pc_online), Toast.LENGTH_SHORT).show();
            return;
        }

        if (computer.macAddress == null) {
            Toast.makeText(PcView.this, getResources().getString(R.string.wol_no_mac), Toast.LENGTH_SHORT).show();
            return;
        }

        new Thread(new Runnable() {
            @Override
            public void run() {
                String message;
                try {
                    WakeOnLanSender.sendWolPacket(computer);
                    message = getResources().getString(R.string.wol_waking_msg);
                } catch (IOException e) {
                    message = getResources().getString(R.string.wol_fail);
                }

                final String toastMessage = message;
                runOnUiThread(new Runnable() {
                    @Override
                    public void run() {
                        Toast.makeText(PcView.this, toastMessage, Toast.LENGTH_LONG).show();
                    }
                });
            }
        }).start();
    }

    private void doUnpair(final ComputerDetails computer) {
        if (computer.state == ComputerDetails.State.OFFLINE || computer.activeAddress == null) {
            Toast.makeText(PcView.this, getResources().getString(R.string.error_pc_offline), Toast.LENGTH_SHORT).show();
            return;
        }
        if (managerBinder == null) {
            Toast.makeText(PcView.this, getResources().getString(R.string.error_manager_not_running), Toast.LENGTH_LONG).show();
            return;
        }

        Toast.makeText(PcView.this, getResources().getString(R.string.unpairing), Toast.LENGTH_SHORT).show();
        new Thread(new Runnable() {
            @Override
            public void run() {
                NvHTTP httpConn;
                String message;
                try {
                    httpConn = new NvHTTP(ServerHelper.getCurrentAddressFromComputer(computer),
                            computer.httpsPort, managerBinder.getUniqueId(), computer.serverCert,
                            PlatformBinding.getCryptoProvider(PcView.this));
                    if (httpConn.getPairState() == PairingManager.PairState.PAIRED) {
                        httpConn.unpair();
                        if (httpConn.getPairState() == PairingManager.PairState.NOT_PAIRED) {
                            message = getResources().getString(R.string.unpair_success);
                        }
                        else {
                            message = getResources().getString(R.string.unpair_fail);
                        }
                    }
                    else {
                        message = getResources().getString(R.string.unpair_error);
                    }
                } catch (UnknownHostException e) {
                    message = getResources().getString(R.string.error_unknown_host);
                } catch (FileNotFoundException e) {
                    message = getResources().getString(R.string.error_404);
                } catch (XmlPullParserException | IOException e) {
                    message = e.getMessage();
                    e.printStackTrace();
                }

                final String toastMessage = message;
                runOnUiThread(new Runnable() {
                    @Override
                    public void run() {
                        Toast.makeText(PcView.this, toastMessage, Toast.LENGTH_LONG).show();
                    }
                });
            }
        }).start();
    }

    private void doAppList(ComputerDetails computer, boolean newlyPaired, boolean showHiddenGames) {
        if (computer.state == ComputerDetails.State.OFFLINE) {
            Toast.makeText(PcView.this, getResources().getString(R.string.error_pc_offline), Toast.LENGTH_SHORT).show();
            return;
        }
        if (managerBinder == null) {
            Toast.makeText(PcView.this, getResources().getString(R.string.error_manager_not_running), Toast.LENGTH_LONG).show();
            return;
        }

        Intent i = new Intent(this, AppView.class);
        i.putExtra(AppView.NAME_EXTRA, computer.name);
        i.putExtra(AppView.UUID_EXTRA, computer.uuid);
        i.putExtra(AppView.NEW_PAIR_EXTRA, newlyPaired);
        i.putExtra(AppView.SHOW_HIDDEN_APPS_EXTRA, showHiddenGames);
        openRemoteActivity(i, computer);
    }

    @Override
    public boolean onContextItemSelected(MenuItem item) {
        AdapterContextMenuInfo info = (AdapterContextMenuInfo) item.getMenuInfo();
        final ComputerObject computer = pcGridAdapter.getItem(info.position);
        if (computer == null) return false;
        switch (item.getItemId()) {
            case PAIR_ID:
                doPair(computer.details);
                return true;

            case UNPAIR_ID:
                doUnpair(computer.details);
                return true;

            case WOL_ID:
                doWakeOnLan(computer.details);
                return true;

            case DELETE_ID:
                if (ActivityManager.isUserAMonkey()) {
                    LimeLog.info("Ignoring delete PC request from monkey");
                    return true;
                }
                UiHelper.displayDeletePcConfirmationDialog(this, computer.details, new Runnable() {
                    @Override
                    public void run() {
                        if (managerBinder == null) {
                            Toast.makeText(PcView.this, getResources().getString(R.string.error_manager_not_running), Toast.LENGTH_LONG).show();
                            return;
                        }
                        removeComputer(computer.details);
                    }
                }, null);
                return true;

            case FULL_APP_LIST_ID:
                doAppList(computer.details, false, true);
                return true;

            case RESUME_ID:
                if (managerBinder == null) {
                    Toast.makeText(PcView.this, getResources().getString(R.string.error_manager_not_running), Toast.LENGTH_LONG).show();
                    return true;
                }

                startRemoteStream(new NvApp("app", computer.details.runningGameId, false), computer.details, managerBinder, false);
                return true;

            case QUIT_ID:
                if (managerBinder == null) {
                    Toast.makeText(PcView.this, getResources().getString(R.string.error_manager_not_running), Toast.LENGTH_LONG).show();
                    return true;
                }

                // Display a confirmation dialog first
                UiHelper.displayQuitConfirmationDialog(this, new Runnable() {
                    @Override
                    public void run() {
                        ServerHelper.doQuit(PcView.this, computer.details,
                                new NvApp("app", 0, false), managerBinder, null);
                    }
                }, null);
                return true;

            case VIEW_DETAILS_ID:
                Dialog.displayDialog(PcView.this, getResources().getString(R.string.title_details), computer.details.toString(), false);
                return true;

            case TEST_NETWORK_ID:
                ServerHelper.doNetworkTest(PcView.this);
                return true;

            case GAMESTREAM_EOL_ID:
                HelpLauncher.launchGameStreamEolFaq(PcView.this);
                return true;

            default:
                return super.onContextItemSelected(item);
        }
    }
    
    private void removeComputer(ComputerDetails details) {
        LinkDeskDirect.forget(this, details.uuid);
        presence.forget(details.uuid);
        managerBinder.removeComputer(details);
        if (details.uuid.equals(directStatusUuid)) setDirectStatus(null, 0);

        new DiskAssetLoader(this).deleteAssetsForComputer(details.uuid);

        // Delete hidden games preference value
        getSharedPreferences(AppView.HIDDEN_APPS_PREF_FILENAME, MODE_PRIVATE)
                .edit()
                .remove(details.uuid)
                .apply();

        for (ComputerObject computer : pcGridAdapter.computers()) {
            if (details.equals(computer.details)) {
                // Disable or delete shortcuts referencing this PC
                shortcutHelper.disableComputerShortcut(details,
                        getResources().getString(R.string.scut_deleted_pc));

                pcGridAdapter.removeComputer(computer);
                pcGridAdapter.notifyDataSetChanged();

                if (pcGridAdapter.getCount() == 0) {
                    // Show the "Discovery in progress" view
                    noPcFoundLayout.setVisibility(View.VISIBLE);
                }

                break;
            }
        }
    }
    
    private boolean knownComputer(ComputerDetails pc) {
        return pc.serverCert != null || pc.manualAddress != null || pc.pairState == PairState.PAIRED ||
                recentComputerIds().contains(pc.uuid);
    }

    private void updateComputer(ComputerDetails details) {
        if (!knownComputer(details) && (SystemClock.elapsedRealtime() >= nearbyUntil ||
                details.state != ComputerDetails.State.ONLINE)) return;
        ComputerObject existingEntry = null;

        for (ComputerObject computer : pcGridAdapter.computers()) {
            // Check if this is the same computer
            if (details.uuid.equals(computer.details.uuid)) {
                existingEntry = computer;
                break;
            }
        }

        if (existingEntry != null) {
            // Replace the information in the existing entry
            existingEntry.details = details;
        }
        else {
            // Add a new entry
            pcGridAdapter.addComputer(new ComputerObject(details));

            // Remove the "Discovery in progress" view
            noPcFoundLayout.setVisibility(View.INVISIBLE);
        }

        // Notify the view that the data has changed
        pcGridAdapter.notifyDataSetChanged();
        if (detailComputer != null && detailComputer.uuid.equals(details.uuid)) {
            detailComputer = details;
            updateDeviceDetails();
        }
    }

    @Override
    public int getAdapterFragmentLayoutId() {
        return R.layout.pc_grid_view;
    }

    @Override
    public void receiveAbsListView(AbsListView listView) {
        listView.setAdapter(pcGridAdapter);
        listView.setOnItemClickListener(new OnItemClickListener() {
            @Override
            public void onItemClick(AdapterView<?> arg0, View arg1, int pos,
                                    long id) {
                ComputerObject computer = pcGridAdapter.getItem(pos);
                if (computer == null) {
                    pcGridAdapter.toggleGroup(pos);
                } else {
                    showDeviceDetails(computer.details);
                }
            }
        });
        registerForContextMenu(listView);
    }

    public static class ComputerObject {
        public ComputerDetails details;

        public ComputerObject(ComputerDetails details) {
            if (details == null) {
                throw new IllegalArgumentException("details must not be null");
            }
            this.details = details;
        }

        @Override
        public String toString() {
            return details.name;
        }
    }
}
