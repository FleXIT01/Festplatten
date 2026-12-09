package io.github.flexit01.fpt;

import java.io.InputStream;
import java.net.URL;
import java.util.Scanner;

import javax.net.ssl.HttpsURLConnection;

/**
 * Prüft die App-Logik ohne Android auf dem PC (android/test/run.sh):
 * Link aus dem QR-Code lesen, gegen eine echte fpt-Fernbedienung mit dem Schlüssel-Kennwort verbinden,
 * falsches Kennwort ablehnen, Versionsvergleich und SHA256SUMS.txt.
 */
public class JvmTest {
    static int fails;

    static void check(boolean ok, String what) {
        System.out.println((ok ? "OK      " : "FEHLER  ") + what);
        if (!ok) fails++;
    }

    static int get(String url, String pin) throws Exception {
        HttpsURLConnection h = (HttpsURLConnection) new URL(url).openConnection();
        h.setSSLSocketFactory(Pin.pinnedFactory(pin));
        h.setHostnameVerifier(Pin.ANY_HOST);
        int code = h.getResponseCode();
        InputStream in = code == 200 ? h.getInputStream() : h.getErrorStream();
        if (in != null) in.close();
        return code;
    }

    public static void main(String[] a) throws Exception {
        String qr = a[0];
        Link l = Link.parse(qr);
        check(l != null && l.pin != null && l.pin.length() == 22, "QR-Link gelesen, Schlüssel-Kennwort k vorhanden: " + qr);
        check(Link.parse("Hier der Link: " + qr + " bitte öffnen") != null, "Link mitten in geteiltem Text erkannt");
        check(Link.parse("https://192.168.1.5:8444/") == null, "Link ohne Zugangscode abgelehnt");
        check(Link.parse("http://192.168.1.5:8444/?t=0123456789abcdef0123456789abcdef") == null, "unverschlüsselter Link abgelehnt");
        check(l.sameServer(l.url.replace("/?t=", "/api/info?t=")) && !l.sameServer("https://github.com/"), "gleicher Server vs. fremde Seite");

        int ok = get(l.url.replace("/?t=", "/api/info?t="), l.pin);
        check(ok == 200, "Verbindung mit passendem Schlüssel zur echten fpt-Fernbedienung (HTTP " + ok + ")");
        char c = l.pin.charAt(5);
        String wrong = l.pin.substring(0, 5) + (c == 'A' ? 'B' : 'A') + l.pin.substring(6);
        boolean refused;
        try {
            get(l.url, wrong);
            refused = false;
        } catch (javax.net.ssl.SSLException e) {
            refused = true;
        }
        check(refused, "falsches Schlüssel-Kennwort → Verbindung abgelehnt, nichts übertragen");

        check(Versions.newer("v2.8.0", "2.7.0") && !Versions.newer("v2.7.0", "2.7.0") && Versions.newer("v2.10.0", "2.9.9") && !Versions.newer("v2.7.0-rc1", "2.7.0"), "Versionsvergleich");
        String sums = "aaaa  x\n" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789ABCDEF  fpt-fernbedienung.apk\n" + "1111111111111111111111111111111111111111111111111111111111111111 *fpt-linux-amd64\n";
        check("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef".equals(Versions.sumFor(sums, "fpt-fernbedienung.apk"))
                && Versions.sumFor(sums, "fpt-linux-amd64") != null && Versions.sumFor(sums, "fehlt.apk") == null, "SHA256SUMS.txt lesen");
        check(Pin.base64url(new byte[] {(byte) 0xfb, (byte) 0xff}).equals("-_8") && Pin.base64url(new byte[16]).length() == 22, "Base64url");
        if (fails > 0) {
            System.out.println(fails + " Fehler");
            System.exit(1);
        }
        System.out.println("App-Logik auf dem PC: alles in Ordnung");
    }
}
