package io.github.flexit01.fpt;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.DialogInterface;
import android.content.Intent;
import android.content.pm.PackageInstaller;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.text.format.DateUtils;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import java.io.File;

/**
 * Startseite: QR-Code scannen, zuletzt verbundene Rechner, Link einfügen, Aktualisierung.
 * Öffnet auch Links aus der Kamera-App („Mit fpt öffnen“) und geteilte Links direkt.
 */
public class MainActivity extends Activity {
    static final int SCAN = 1;
    static final int ACCENT = 0xff1f6feb;

    private LinearLayout recent, updateBox;
    private TextView updateText;
    private Button updateBtn;
    private ProgressBar updateBar;
    private Updater.Release found;
    private final Handler ui = new Handler(Looper.getMainLooper());

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        setTitle(getString(R.string.app_name));
        build();
        offer(Updater.remembered(this)); // Hinweis bleibt, auch wenn Android die Ansicht neu aufbaut oder die App neu startet
        handle(getIntent());
    }

    @Override
    protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        setIntent(i);
        handle(i);
    }

    @Override
    protected void onResume() {
        super.onResume();
        showRecent();
        long last = getSharedPreferences("fpt", 0).getLong("lastCheck", 0);
        if (System.currentTimeMillis() - last > 6 * 3600 * 1000L) checkUpdate(false);
    }

    private int dp(int v) {
        return (int) (v * getResources().getDisplayMetrics().density + 0.5f);
    }

    private TextView text(String s, int sp, boolean bold, int color) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(sp);
        t.setTextColor(color);
        if (bold) t.setTypeface(Typeface.DEFAULT_BOLD);
        t.setPadding(0, dp(4), 0, dp(4));
        return t;
    }

    private Button button(String s, boolean primary) {
        Button btn = new Button(this);
        btn.setText(s);
        btn.setAllCaps(false);
        btn.setTextSize(16);
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(12));
        if (primary) {
            bg.setColor(ACCENT);
            btn.setTextColor(Color.WHITE);
        } else {
            bg.setColor(0xfff3f5f8);
            bg.setStroke(dp(1), 0xffdfe4ea);
            btn.setTextColor(0xff18202b);
        }
        btn.setBackground(bg);
        btn.setPadding(dp(16), dp(14), dp(16), dp(14));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.setMargins(0, dp(6), 0, dp(6));
        btn.setLayoutParams(lp);
        return btn;
    }

    private void build() {
        ScrollView sv = new ScrollView(this);
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setPadding(dp(20), dp(16), dp(20), dp(24));
        sv.addView(root);

        updateBox = new LinearLayout(this);
        updateBox.setOrientation(LinearLayout.VERTICAL);
        updateBox.setPadding(dp(14), dp(10), dp(14), dp(10));
        GradientDrawable ub = new GradientDrawable();
        ub.setCornerRadius(dp(12));
        ub.setColor(0xffdafbe1);
        updateBox.setBackground(ub);
        updateText = text("", 15, true, 0xff1a7f37);
        updateBar = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        updateBar.setVisibility(View.GONE);
        updateBtn = button(L.t("Jetzt aktualisieren", "Update now"), true);
        updateBtn.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                runUpdate();
            }
        });
        updateBox.addView(updateText);
        updateBox.addView(updateBar);
        updateBox.addView(updateBtn);
        updateBox.setVisibility(View.GONE);
        root.addView(updateBox);

        root.addView(text(L.t("Rechner mit fpt vom Handy aus bedienen", "Control a computer running fpt from your phone"), 20, true, 0xff18202b));
        root.addView(text(L.t("Am Rechner die Fernbedienung starten (Live-System: startet von selbst, sonst „fpt gui --remote“). Das Handy muss im selben Netz sein – oder per USB-Tethering angesteckt.",
                "Start the remote control on the computer (live system: starts automatically, otherwise “fpt gui --remote”). The phone must be on the same network – or connected via USB tethering."), 15, false, 0xff5f6b7a));

        Button scan = button(L.t("QR-Code scannen", "Scan QR code"), true);
        scan.setTextSize(18);
        scan.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                startActivityForResult(new Intent(MainActivity.this, ScanActivity.class), SCAN);
            }
        });
        root.addView(scan);

        recent = new LinearLayout(this);
        recent.setOrientation(LinearLayout.VERTICAL);
        root.addView(recent);

        root.addView(text(L.t("Oder Link einfügen", "Or paste the link"), 15, true, 0xff18202b));
        final EditText in = new EditText(this);
        in.setHint("https://192.168.…:8444/?t=…");
        in.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        in.setSingleLine(true);
        root.addView(in);
        Button go = button(L.t("Verbinden", "Connect"), false);
        go.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                open(in.getText().toString());
            }
        });
        root.addView(go);

        TextView ver = text(L.t("Version ", "Version ") + Updater.installedVersion(this), 13, false, 0xff5f6b7a);
        ver.setPadding(0, dp(24), 0, 0);
        root.addView(ver);
        Button check = button(L.t("Nach Aktualisierung suchen", "Check for updates"), false);
        check.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                checkUpdate(true);
            }
        });
        root.addView(check);
        setContentView(sv);
    }

    private void showRecent() {
        recent.removeAllViews();
        java.util.List<Store.Entry> list = Store.list(this);
        if (list.isEmpty()) return;
        recent.addView(text(L.t("Zuletzt verbunden", "Recent"), 15, true, 0xff18202b));
        for (final Store.Entry e : list) {
            Button b = button(e.host + "  ·  " + DateUtils.getRelativeTimeSpanString(e.time), false);
            b.setGravity(Gravity.START | Gravity.CENTER_VERTICAL);
            b.setOnClickListener(new View.OnClickListener() {
                public void onClick(View v) {
                    open(e.url);
                }
            });
            b.setOnLongClickListener(new View.OnLongClickListener() {
                public boolean onLongClick(View v) {
                    Store.forget(MainActivity.this, e.host);
                    showRecent();
                    return true;
                }
            });
            recent.addView(b);
        }
    }

    private void handle(Intent i) {
        if (i == null) return;
        String a = i.getAction();
        if (Updater.ACTION_INSTALLED.equals(a)) {
            installResult(i);
        } else if (Intent.ACTION_VIEW.equals(a) && i.getData() != null) {
            open(i.getData().toString());
        } else if (Intent.ACTION_SEND.equals(a)) {
            open(i.getStringExtra(Intent.EXTRA_TEXT));
        }
        Updater.api(this, i); // Testadresse merken (nur debugfähige Fassung)
    }

    void open(String s) {
        Link l = Link.parse(s);
        if (l == null) {
            Toast.makeText(this, L.t("Kein fpt-Link – bitte den QR-Code der fpt-Fernbedienung verwenden.", "Not an fpt link – please use the QR code of the fpt remote control."), Toast.LENGTH_LONG).show();
            return;
        }
        startActivity(new Intent(this, WebActivity.class).putExtra("url", l.url));
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        if (req == SCAN && res == RESULT_OK && data != null) open(data.getStringExtra("url"));
    }

    // ---------- Aktualisierung ----------

    private void checkUpdate(final boolean manual) {
        final String api = Updater.api(this, null);
        final String mine = Updater.installedVersion(this);
        if (manual) Toast.makeText(this, L.t("Suche …", "Checking …"), Toast.LENGTH_SHORT).show();
        new Thread(new Runnable() {
            public void run() {
                try {
                    final Updater.Release r = Updater.latest(api);
                    getSharedPreferences("fpt", 0).edit().putLong("lastCheck", System.currentTimeMillis()).apply();
                    ui.post(new Runnable() {
                        public void run() {
                            Updater.remember(MainActivity.this, r);
                            if (!offer(r) && manual) {
                                Toast.makeText(MainActivity.this, L.t("fpt ist aktuell (", "fpt is up to date (") + mine + ")", Toast.LENGTH_LONG).show();
                            }
                        }
                    });
                } catch (final Exception e) {
                    if (manual) ui.post(new Runnable() {
                        public void run() {
                            Toast.makeText(MainActivity.this, L.t("Prüfung nicht möglich: ", "Check not possible: ") + e.getMessage(), Toast.LENGTH_LONG).show();
                        }
                    });
                }
            }
        }).start();
    }

    /** Zeigt den Hinweis, wenn r neuer ist als die installierte App. Ein laufendes Update wird nicht gestört. */
    private boolean offer(Updater.Release r) {
        String mine = Updater.installedVersion(this);
        boolean newer = r.apkUrl != null && Versions.newer(r.version, mine);
        if (!updateBtn.isEnabled()) return newer;
        found = newer ? r : null;
        if (newer) updateText.setText(L.t("Neue Version ", "New version ") + r.version.replaceFirst("^v", "") + L.t(" verfügbar (installiert: ", " available (installed: ") + mine + ")");
        updateBox.setVisibility(newer ? View.VISIBLE : View.GONE);
        return newer;
    }

    private void runUpdate() {
        if (found == null || !Updater.mayInstall(this)) return;
        updateBtn.setEnabled(false);
        updateBar.setVisibility(View.VISIBLE);
        updateText.setText(L.t("Lade und prüfe …", "Downloading and verifying …"));
        final Updater.Release r = found;
        new Thread(new Runnable() {
            public void run() {
                try {
                    final File f = Updater.download(MainActivity.this, r, new Updater.Progress() {
                        public void on(final long done, final long total) {
                            ui.post(new Runnable() {
                                public void run() {
                                    if (total > 0) updateBar.setProgress((int) (done * 100 / total));
                                }
                            });
                        }
                    });
                    ui.post(new Runnable() {
                        public void run() {
                            try {
                                updateText.setText(L.t("Geprüft – Android fragt jetzt nach der Installation.", "Verified – Android now asks to install."));
                                Updater.install(MainActivity.this, f);
                            } catch (Exception e) {
                                failed(e.getMessage());
                            }
                        }
                    });
                } catch (final Exception e) {
                    ui.post(new Runnable() {
                        public void run() {
                            failed(e.getMessage());
                        }
                    });
                }
            }
        }).start();
    }

    private void failed(String msg) {
        updateBtn.setEnabled(true);
        updateBar.setVisibility(View.GONE);
        updateText.setText(L.t("Aktualisieren nicht möglich: ", "Update not possible: ") + msg);
    }

    private void installResult(Intent i) {
        int st = i.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE);
        if (st == PackageInstaller.STATUS_PENDING_USER_ACTION) {
            Intent confirm = (Intent) i.getParcelableExtra(Intent.EXTRA_INTENT);
            if (confirm != null) startActivity(confirm.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        } else if (st == PackageInstaller.STATUS_SUCCESS) {
            Toast.makeText(this, L.t("Aktualisiert.", "Updated."), Toast.LENGTH_LONG).show();
        } else {
            String m = i.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE);
            if (st == PackageInstaller.STATUS_FAILURE_CONFLICT || st == PackageInstaller.STATUS_FAILURE_INCOMPATIBLE) {
                m = L.t("Die neue Fassung ist anders signiert. Einmalig: App deinstallieren und neu installieren.",
                        "The new build has a different signature. Once: uninstall and reinstall the app.");
            }
            if (st != PackageInstaller.STATUS_FAILURE_ABORTED) failed(m == null ? "Status " + st : m);
            else failed(L.t("abgebrochen", "cancelled"));
        }
    }

    static void alert(final Activity a, String title, String msg, String okText, DialogInterface.OnClickListener ok, String other, DialogInterface.OnClickListener otherL) {
        AlertDialog.Builder b = new AlertDialog.Builder(a).setTitle(title).setMessage(msg).setPositiveButton(okText, ok);
        if (other != null) b.setNegativeButton(other, otherL);
        b.setCancelable(true).show();
    }

    static void openExternal(Activity a, String url) {
        try {
            a.startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(url)));
        } catch (Exception ignored) {
        }
    }
}
