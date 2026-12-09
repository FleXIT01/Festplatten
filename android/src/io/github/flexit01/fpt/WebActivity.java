package io.github.flexit01.fpt;

import android.app.Activity;
import android.content.ContentValues;
import android.content.DialogInterface;
import android.content.Intent;
import android.net.Uri;
import android.net.http.SslCertificate;
import android.net.http.SslError;
import android.os.Build;
import android.os.Bundle;
import android.os.Environment;
import android.util.Base64;
import android.view.View;
import android.view.WindowManager;
import android.webkit.DownloadListener;
import android.webkit.JavascriptInterface;
import android.webkit.SslErrorHandler;
import android.webkit.URLUtil;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Toast;

import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.URL;
import java.security.cert.X509Certificate;

import javax.net.ssl.HttpsURLConnection;

/**
 * Die fpt-Oberfläche im Vollbild. Statt einer Zertifikatswarnung prüft die App den Schlüssel des
 * Servers gegen das Kennwort „k“ aus dem QR-Code; passt er nicht, wird nicht verbunden. Links nach
 * außen öffnen im Browser, Downloads (Zertifikate, CSV) landen im Download-Ordner.
 */
public class WebActivity extends Activity {
    private WebView web;
    private Link link;
    private boolean allowUnpinned, shownError, remembered;

    @Override
    protected void onCreate(Bundle b) {
        super.onCreate(b);
        link = Link.parse(getIntent().getStringExtra("url"));
        if (link == null) {
            finish();
            return;
        }
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON); // lange Aufträge beobachten
        web = new WebView(this);
        setContentView(web);
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setSupportMultipleWindows(false);
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        s.setUserAgentString(s.getUserAgentString() + " fpt-android/" + Updater.installedVersion(this));
        web.addJavascriptInterface(new Bridge(), "FptApp");
        web.setWebChromeClient(new WebChromeClient() {
            @Override
            public void onCloseWindow(WebView w) {
                finish();
            }
        });
        web.setWebViewClient(new Client());
        web.setDownloadListener(new DownloadListener() {
            public void onDownloadStart(String url, String ua, String cd, String mime, long len) {
                download(url, URLUtil.guessFileName(url, cd, mime));
            }
        });
        if (link.pin == null) {
            MainActivity.alert(this, L.t("Ältere fpt-Version", "Older fpt version"),
                    L.t("Der QR-Code enthält keinen Schlüssel – die Verbindung kann nicht geprüft werden. Nur im eigenen, vertrauenswürdigen Netz fortfahren. (Ab fpt 2.7 entfällt diese Frage.)",
                            "The QR code contains no key – the connection cannot be verified. Only continue on your own trusted network. (From fpt 2.7 this question no longer appears.)"),
                    L.t("Trotzdem verbinden", "Connect anyway"), new DialogInterface.OnClickListener() {
                        public void onClick(DialogInterface d, int w) {
                            allowUnpinned = true;
                            web.loadUrl(link.url);
                        }
                    }, L.t("Abbrechen", "Cancel"), new DialogInterface.OnClickListener() {
                        public void onClick(DialogInterface d, int w) {
                            finish();
                        }
                    });
        } else {
            web.loadUrl(link.url);
        }
    }

    @Override
    public void onBackPressed() {
        if (web != null && web.canGoBack()) web.goBack();
        else super.onBackPressed();
    }

    @Override
    protected void onDestroy() {
        if (web != null) web.destroy();
        super.onDestroy();
    }

    private static X509Certificate x509(SslCertificate sc) {
        try { // ab Android 10 direkt
            Object o = SslCertificate.class.getMethod("getX509Certificate").invoke(sc);
            if (o instanceof X509Certificate) return (X509Certificate) o;
        } catch (Exception ignored) {
        }
        try {
            byte[] der = SslCertificate.saveState(sc).getByteArray("x509-certificate");
            return der != null ? Pin.parse(der) : null;
        } catch (Exception e) {
            return null;
        }
    }

    private class Client extends WebViewClient {
        @Override
        public void onReceivedSslError(WebView v, SslErrorHandler h, SslError e) {
            X509Certificate c = x509(e.getCertificate());
            if (link.pin != null ? Pin.matches(c, link.pin) : allowUnpinned) {
                h.proceed(); // Schlüssel aus dem QR-Code bestätigt (Name/Aussteller sind bei fpt selbst ausgestellt)
                return;
            }
            h.cancel();
            problem(L.t("Schlüssel passt nicht", "Key does not match"),
                    L.t("Der Rechner unter dieser Adresse ist nicht die fpt-Fernbedienung aus dem QR-Code (oder fpt wurde neu gestartet). Es wurde nichts übertragen. Bitte den QR-Code neu scannen.",
                            "The computer at this address is not the fpt remote from the QR code (or fpt was restarted). Nothing was sent. Please scan the QR code again."));
        }

        @Override
        public boolean shouldOverrideUrlLoading(WebView v, String url) {
            if (link.sameServer(url)) return false;
            MainActivity.openExternal(WebActivity.this, url);
            return true;
        }

        @Override
        public void onPageFinished(WebView v, String url) {
            if (!remembered && link.sameServer(url) && !shownError) {
                remembered = true;
                Store.remember(WebActivity.this, link);
            }
        }

        @Override
        public void onReceivedHttpError(WebView v, WebResourceRequest r, WebResourceResponse resp) {
            if (r.isForMainFrame() && resp.getStatusCode() == 401) {
                Store.forget(WebActivity.this, link.host);
                problem(L.t("Verbindung abgelaufen", "Connection expired"),
                        L.t("fpt wurde neu gestartet – der Zugangscode ist neu. Bitte den QR-Code am Rechner neu scannen.",
                                "fpt was restarted – the access code changed. Please scan the QR code on the computer again."));
            }
        }

        @Override
        @SuppressWarnings("deprecation")
        public void onReceivedError(WebView v, int code, String desc, String failing) {
            if (failing != null && link.sameServer(failing) && code != ERROR_FAILED_SSL_HANDSHAKE) {
                problem(L.t("fpt nicht erreichbar", "fpt not reachable"),
                        L.t("Läuft die Fernbedienung am Rechner, und ist das Handy im selben Netz (WLAN, Kabel am Router oder USB-Tethering)? ", "Is the remote running on the computer and is the phone on the same network (Wi-Fi, router cable or USB tethering)? ") + "(" + desc + ")");
            }
        }
    }

    private void problem(String title, String msg) {
        if (shownError || isFinishing()) return;
        shownError = true;
        MainActivity.alert(this, title, msg, L.t("QR-Code scannen", "Scan QR code"), new DialogInterface.OnClickListener() {
            public void onClick(DialogInterface d, int w) {
                startActivity(new Intent(WebActivity.this, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP));
                startActivity(new Intent(WebActivity.this, ScanActivity.class));
                finish();
            }
        }, L.t("Erneut versuchen", "Try again"), new DialogInterface.OnClickListener() {
            public void onClick(DialogInterface d, int w) {
                shownError = false;
                web.loadUrl(link.url);
            }
        });
    }

    // ---------- Dateien speichern ----------

    /** Für die Oberfläche: window.FptApp.saveBase64(...) bzw. .download(...) */
    private class Bridge {
        @JavascriptInterface
        public void saveBase64(String name, String mime, String b64) {
            try {
                saved(save(name, mime, Base64.decode(b64, Base64.DEFAULT), null));
            } catch (Exception e) {
                toast(L.t("Speichern nicht möglich: ", "Could not save: ") + e.getMessage());
            }
        }

        @JavascriptInterface
        public void download(String url, String name) {
            WebActivity.this.download(url, name);
        }

        @JavascriptInterface
        public String version() {
            return Updater.installedVersion(WebActivity.this);
        }
    }

    private void download(final String url, final String name) {
        if (!link.sameServer(url)) {
            MainActivity.openExternal(this, url);
            return;
        }
        toast(L.t("Lade ", "Downloading ") + name + " …");
        new Thread(new Runnable() {
            public void run() {
                try {
                    HttpsURLConnection h = (HttpsURLConnection) new URL(url).openConnection();
                    if (link.pin != null) {
                        h.setSSLSocketFactory(Pin.pinnedFactory(link.pin));
                        h.setHostnameVerifier(Pin.ANY_HOST);
                    }
                    h.setRequestProperty("X-FPT-Token", link.token);
                    if (h.getResponseCode() != 200) throw new Exception("HTTP " + h.getResponseCode());
                    String mime = h.getContentType();
                    InputStream in = h.getInputStream();
                    try {
                        saved(save(name, mime != null ? mime.split(";")[0] : "application/octet-stream", null, in));
                    } finally {
                        in.close();
                    }
                } catch (Exception e) {
                    toast(L.t("Download nicht möglich: ", "Download failed: ") + e.getMessage());
                }
            }
        }).start();
    }

    /** Im öffentlichen Download-Ordner speichern (ab Android 10 ohne Berechtigung), sonst im App-Ordner. */
    private Uri save(String name, String mime, byte[] data, InputStream in) throws Exception {
        name = name.replaceAll("[\\\\/:*?\"<>|]", "_");
        if (Build.VERSION.SDK_INT >= 29) {
            ContentValues v = new ContentValues();
            v.put("_display_name", name);
            v.put("mime_type", mime);
            v.put("relative_path", Environment.DIRECTORY_DOWNLOADS + "/fpt");
            Uri u = getContentResolver().insert(Uri.parse("content://media/external/downloads"), v);
            if (u == null) throw new Exception("MediaStore");
            OutputStream out = getContentResolver().openOutputStream(u);
            try {
                copy(data, in, out);
            } finally {
                out.close();
            }
            return u;
        }
        File dir = getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS);
        File f = new File(dir, name);
        OutputStream out = new FileOutputStream(f);
        try {
            copy(data, in, out);
        } finally {
            out.close();
        }
        return Uri.fromFile(f);
    }

    private static void copy(byte[] data, InputStream in, OutputStream out) throws Exception {
        if (data != null) {
            out.write(data);
            return;
        }
        byte[] buf = new byte[65536];
        int n;
        while ((n = in.read(buf)) > 0) out.write(buf, 0, n);
    }

    private void saved(final Uri u) {
        runOnUiThread(new Runnable() {
            public void run() {
                Toast.makeText(WebActivity.this, L.t("Gespeichert in Downloads/fpt", "Saved to Downloads/fpt"), Toast.LENGTH_LONG).show();
                if ("content".equals(u.getScheme())) {
                    try {
                        startActivity(new Intent(Intent.ACTION_VIEW).setDataAndType(u, getContentResolver().getType(u)).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION));
                    } catch (Exception ignored) { // keine App zum Anzeigen – Datei liegt trotzdem in Downloads
                    }
                }
            }
        });
    }

    private void toast(final String s) {
        runOnUiThread(new Runnable() {
            public void run() {
                Toast.makeText(WebActivity.this, s, Toast.LENGTH_LONG).show();
            }
        });
    }

}
