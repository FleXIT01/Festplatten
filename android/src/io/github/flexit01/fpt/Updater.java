package io.github.flexit01.fpt;

import android.app.Activity;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageInstaller;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Build;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.security.MessageDigest;

/**
 * Selbst-Aktualisierung wie bei fpt am PC: neueste Veröffentlichung auf GitHub abfragen, die App-Datei
 * laden, gegen SHA256SUMS.txt prüfen und mit dem Android-Installer einspielen (ein Tipp auf
 * „Aktualisieren“). Android installiert ein Update nur, wenn es mit demselben Schlüssel signiert ist.
 */
final class Updater {
    static final String API = "https://api.github.com/repos/FleXIT01/Festplatten/releases/latest";
    static final String ASSET = "fpt-fernbedienung.apk";
    static final String ACTION_INSTALLED = "io.github.flexit01.fpt.INSTALL_STATUS";

    static final class Release {
        String version, apkUrl, sumsUrl, page;
    }

    interface Progress {
        void on(long done, long total);
    }

    private Updater() { }

    /** Abfrage-Adresse; im Test (nur debugfähige Fassung) per Startparameter austauschbar. */
    static String api(Context c, Intent start) {
        boolean debug = (c.getApplicationInfo().flags & ApplicationInfo.FLAG_DEBUGGABLE) != 0;
        String o = start != null ? start.getStringExtra("updateApi") : null;
        if (debug && o != null) {
            c.getSharedPreferences("fpt", 0).edit().putString("updateApi", o).apply();
        }
        String saved = debug ? c.getSharedPreferences("fpt", 0).getString("updateApi", null) : null;
        return saved != null ? saved : API;
    }

    static String installedVersion(Context c) {
        try {
            return c.getPackageManager().getPackageInfo(c.getPackageName(), 0).versionName;
        } catch (PackageManager.NameNotFoundException e) {
            return "0";
        }
    }

    static Release latest(String api) throws Exception {
        JSONObject o = new JSONObject(get(api, 1 << 20));
        Release r = new Release();
        r.version = o.optString("tag_name", "");
        r.page = o.optString("html_url", "");
        JSONArray a = o.optJSONArray("assets");
        for (int i = 0; a != null && i < a.length(); i++) {
            JSONObject x = a.getJSONObject(i);
            if (ASSET.equals(x.optString("name"))) r.apkUrl = x.optString("browser_download_url");
            if ("SHA256SUMS.txt".equals(x.optString("name"))) r.sumsUrl = x.optString("browser_download_url");
        }
        return r;
    }

    /** Merkt sich die zuletzt gefundene Veröffentlichung (nur in den privaten Einstellungen der App). */
    static void remember(Context c, Release r) {
        c.getSharedPreferences("fpt", 0).edit().putString("relVersion", r.version).putString("relApk", r.apkUrl)
                .putString("relSums", r.sumsUrl).putString("relPage", r.page).apply();
    }

    static Release remembered(Context c) {
        SharedPreferences p = c.getSharedPreferences("fpt", 0);
        Release r = new Release();
        r.version = p.getString("relVersion", "0");
        r.apkUrl = p.getString("relApk", null);
        r.sumsUrl = p.getString("relSums", null);
        r.page = p.getString("relPage", "");
        return r;
    }

    /** Lädt die App-Datei und prüft sie; liefert die geprüfte Datei. */
    static File download(Context c, Release r, Progress p) throws Exception {
        if (r.apkUrl == null || r.sumsUrl == null) throw new IOException(L.t("Diese Version enthält keine Android-App.", "This release has no Android app."));
        String want = Versions.sumFor(get(r.sumsUrl, 1 << 20), ASSET);
        if (want == null) throw new IOException(L.t("Prüfsumme der App fehlt in SHA256SUMS.txt.", "App checksum missing from SHA256SUMS.txt."));
        File f = new File(c.getCacheDir(), "update.apk");
        HttpURLConnection h = open(r.apkUrl);
        long total = h.getContentLength();
        MessageDigest md = MessageDigest.getInstance("SHA-256");
        InputStream in = h.getInputStream();
        OutputStream out = new FileOutputStream(f);
        try {
            byte[] buf = new byte[65536];
            long done = 0;
            int n;
            while ((n = in.read(buf)) > 0) {
                out.write(buf, 0, n);
                md.update(buf, 0, n);
                done += n;
                if (p != null) p.on(done, total);
                if (done > 200L << 20) throw new IOException("zu groß");
            }
        } finally {
            out.close();
            in.close();
        }
        String got = Versions.hex(md.digest());
        if (!got.equals(want)) {
            f.delete();
            throw new IOException(L.t("Prüfsumme stimmt nicht – Download beschädigt oder verändert. Nichts installiert.",
                    "Checksum mismatch – download damaged or altered. Nothing installed."));
        }
        return f;
    }

    /** Darf die App Updates installieren? Sonst öffnet sie die passende Einstellung (einmalig nötig). */
    static boolean mayInstall(Activity a) {
        if (Build.VERSION.SDK_INT < 26) return true;
        try {
            Object ok = PackageManager.class.getMethod("canRequestPackageInstalls").invoke(a.getPackageManager());
            if (Boolean.TRUE.equals(ok)) return true;
        } catch (Exception e) {
            return true;
        }
        a.startActivity(new Intent("android.settings.MANAGE_UNKNOWN_APP_SOURCES", Uri.parse("package:" + a.getPackageName())));
        return false;
    }

    /** Übergibt die geprüfte Datei an den Android-Installer; Ergebnis kommt als ACTION_INSTALLED zurück. */
    static void install(Activity a, File apk) throws IOException {
        PackageInstaller pi = a.getPackageManager().getPackageInstaller();
        PackageInstaller.SessionParams sp = new PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL);
        sp.setAppPackageName(a.getPackageName());
        int id = pi.createSession(sp);
        PackageInstaller.Session s = pi.openSession(id);
        try {
            OutputStream out = s.openWrite("fpt.apk", 0, apk.length());
            InputStream in = new FileInputStream(apk);
            byte[] buf = new byte[65536];
            int n;
            while ((n = in.read(buf)) > 0) out.write(buf, 0, n);
            in.close();
            s.fsync(out);
            out.close();
            Intent back = new Intent(a, MainActivity.class).setAction(ACTION_INSTALLED);
            int flags = PendingIntent.FLAG_UPDATE_CURRENT | (Build.VERSION.SDK_INT >= 31 ? 0x02000000 /* FLAG_MUTABLE */ : 0);
            s.commit(PendingIntent.getActivity(a, id, back, flags).getIntentSender());
        } finally {
            s.close();
        }
    }

    static String get(String url, int max) throws IOException {
        HttpURLConnection h = open(url);
        InputStream in = h.getInputStream();
        try {
            StringBuilder sb = new StringBuilder();
            byte[] buf = new byte[8192];
            int n, total = 0;
            java.io.ByteArrayOutputStream bo = new java.io.ByteArrayOutputStream();
            while ((n = in.read(buf)) > 0) {
                bo.write(buf, 0, n);
                total += n;
                if (total > max) throw new IOException("Antwort zu groß");
            }
            sb.append(bo.toString("UTF-8"));
            return sb.toString();
        } finally {
            in.close();
        }
    }

    private static HttpURLConnection open(String url) throws IOException {
        HttpURLConnection h = (HttpURLConnection) new URL(url).openConnection();
        h.setConnectTimeout(15000);
        h.setReadTimeout(30000);
        h.setRequestProperty("User-Agent", "fpt-android");
        h.setRequestProperty("Accept", url.contains("api.github.com") ? "application/vnd.github+json" : "*/*");
        h.setInstanceFollowRedirects(true);
        int code = h.getResponseCode();
        if (code / 100 != 2) throw new IOException("HTTP " + code + " " + url);
        return h;
    }
}
