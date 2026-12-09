package io.github.flexit01.fpt;

import java.io.ByteArrayInputStream;
import java.security.MessageDigest;
import java.security.cert.CertificateException;
import java.security.cert.CertificateFactory;
import java.security.cert.X509Certificate;
import java.util.Arrays;

import javax.net.ssl.HostnameVerifier;
import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLSession;
import javax.net.ssl.SSLSocketFactory;
import javax.net.ssl.TrustManager;
import javax.net.ssl.X509TrustManager;

/**
 * Schlüssel-Kennwort wie in fpt (gui_remote.go, remotePin): erste 16 Bytes von SHA-256 über den
 * öffentlichen Schlüssel (SubjectPublicKeyInfo), Base64url ohne Auffüllung. fpt stellt sich selbst ein
 * Zertifikat aus; statt einer Browser-Warnung vergleicht die App den Schlüssel mit dem Kennwort „k“
 * aus dem QR-Code. Nur Java-Standardklassen – auch auf dem PC testbar (android/test).
 */
final class Pin {
    private Pin() { }

    static String of(X509Certificate cert) throws Exception {
        byte[] h = MessageDigest.getInstance("SHA-256").digest(cert.getPublicKey().getEncoded());
        return base64url(Arrays.copyOf(h, 16));
    }

    static X509Certificate parse(byte[] der) throws CertificateException {
        return (X509Certificate) CertificateFactory.getInstance("X.509").generateCertificate(new ByteArrayInputStream(der));
    }

    static boolean matches(X509Certificate cert, String pin) {
        if (cert == null || pin == null || pin.isEmpty()) return false;
        try {
            return MessageDigest.isEqual(of(cert).getBytes("US-ASCII"), pin.getBytes("US-ASCII"));
        } catch (Exception e) {
            return false;
        }
    }

    static String base64url(byte[] b) {
        final String abc = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
        StringBuilder sb = new StringBuilder();
        int i = 0;
        for (; i + 2 < b.length; i += 3) {
            int v = (b[i] & 0xff) << 16 | (b[i + 1] & 0xff) << 8 | (b[i + 2] & 0xff);
            sb.append(abc.charAt(v >> 18 & 63)).append(abc.charAt(v >> 12 & 63)).append(abc.charAt(v >> 6 & 63)).append(abc.charAt(v & 63));
        }
        int rest = b.length - i;
        if (rest == 1) {
            int v = (b[i] & 0xff) << 16;
            sb.append(abc.charAt(v >> 18 & 63)).append(abc.charAt(v >> 12 & 63));
        } else if (rest == 2) {
            int v = (b[i] & 0xff) << 16 | (b[i + 1] & 0xff) << 8;
            sb.append(abc.charAt(v >> 18 & 63)).append(abc.charAt(v >> 12 & 63)).append(abc.charAt(v >> 6 & 63));
        }
        return sb.toString();
    }

    /** Verbindung, die nur den Server mit dem passenden Schlüssel akzeptiert (Downloads aus der Oberfläche). */
    static SSLSocketFactory pinnedFactory(final String pin) throws Exception {
        TrustManager tm = new X509TrustManager() {
            public void checkClientTrusted(X509Certificate[] chain, String auth) throws CertificateException {
                throw new CertificateException("nicht vorgesehen");
            }

            public void checkServerTrusted(X509Certificate[] chain, String auth) throws CertificateException {
                if (chain == null || chain.length == 0 || !matches(chain[0], pin)) {
                    throw new CertificateException("Schlüssel passt nicht zum QR-Code");
                }
            }

            public X509Certificate[] getAcceptedIssuers() {
                return new X509Certificate[0];
            }
        };
        SSLContext ctx = SSLContext.getInstance("TLS");
        ctx.init(null, new TrustManager[] {tm}, null);
        return ctx.getSocketFactory();
    }

    /** Name im Zertifikat ist egal – geprüft wird der Schlüssel (pinnedFactory). */
    static final HostnameVerifier ANY_HOST = new HostnameVerifier() {
        public boolean verify(String host, SSLSession s) {
            return true;
        }
    };
}
