package io.github.flexit01.fpt;

import java.net.URI;

/**
 * Link zur fpt-Oberfläche, wie ihn der QR-Code enthält: https://ADRESSE:PORT/?t=ZUGANG&k=SCHLÜSSEL.
 * Nimmt auch Text mit Link darin an (geteilte Nachricht). Nur Java-Standardklassen (auf dem PC testbar).
 */
final class Link {
    final String url, host, token, pin;

    private Link(String url, String host, String token, String pin) {
        this.url = url;
        this.host = host;
        this.token = token;
        this.pin = pin;
    }

    static Link parse(String text) {
        if (text == null) return null;
        int i = text.indexOf("https://");
        if (i < 0) return null;
        int end = i;
        while (end < text.length() && !Character.isWhitespace(text.charAt(end))) end++;
        String s = text.substring(i, end);
        try {
            URI u = new URI(s);
            if (!"https".equalsIgnoreCase(u.getScheme()) || u.getHost() == null) return null;
            String t = query(u.getRawQuery(), "t"), k = query(u.getRawQuery(), "k");
            if (t == null || !t.matches("[0-9a-fA-F]{16,128}")) return null;
            if (k != null && !k.matches("[A-Za-z0-9_-]{22}")) return null;
            int port = u.getPort() > 0 ? u.getPort() : 443;
            String host = u.getHost().contains(":") && !u.getHost().startsWith("[") ? "[" + u.getHost() + "]" : u.getHost();
            String hp = host + ":" + port;
            return new Link("https://" + hp + "/?t=" + t + (k != null ? "&k=" + k : ""), hp, t, k);
        } catch (Exception e) {
            return null;
        }
    }

    private static String query(String q, String name) {
        if (q == null) return null;
        for (String p : q.split("&")) {
            int eq = p.indexOf('=');
            if (eq > 0 && p.substring(0, eq).equals(name)) return p.substring(eq + 1);
        }
        return null;
    }

    /** Gehört eine Adresse zu dieser fpt-Oberfläche (gleicher Rechner und Port)? */
    boolean sameServer(String other) {
        try {
            URI u = new URI(other);
            int port = u.getPort() > 0 ? u.getPort() : 443;
            String h = u.getHost();
            if (h == null) return false;
            if (h.contains(":") && !h.startsWith("[")) h = "[" + h + "]";
            return "https".equalsIgnoreCase(u.getScheme()) && (h + ":" + port).equalsIgnoreCase(host);
        } catch (Exception e) {
            return false;
        }
    }
}
