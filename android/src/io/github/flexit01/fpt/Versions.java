package io.github.flexit01.fpt;

/** Versionsvergleich und SHA256SUMS.txt lesen – reine Java-Logik der Selbst-Aktualisierung (auf dem PC testbar). */
final class Versions {
    private Versions() { }

    /** true, wenn a neuer als b ist („v2.8.0“ > „2.7.0“; Zusätze wie „-rc1“ zählen nicht als neuer). */
    static boolean newer(String a, String b) {
        int[] x = parts(a), y = parts(b);
        for (int i = 0; i < 3; i++) {
            if (x[i] != y[i]) return x[i] > y[i];
        }
        return false;
    }

    static int[] parts(String v) {
        int[] r = new int[3];
        if (v == null) return r;
        v = v.trim();
        if (v.startsWith("v") || v.startsWith("V")) v = v.substring(1);
        String[] p = v.split("[.-]");
        for (int i = 0; i < 3 && i < p.length; i++) {
            try {
                r[i] = Integer.parseInt(p[i]);
            } catch (NumberFormatException e) {
                break;
            }
        }
        return r;
    }

    /** Prüfsumme einer Datei aus SHA256SUMS.txt („HASH  NAME“ bzw. „HASH *NAME“), sonst null. */
    static String sumFor(String sums, String name) {
        if (sums == null) return null;
        for (String line : sums.split("\n")) {
            line = line.trim();
            String[] f = line.split("\\s+", 2);
            if (f.length == 2 && f[0].matches("[0-9a-fA-F]{64}")) {
                String n = f[1].startsWith("*") ? f[1].substring(1) : f[1];
                if (n.equals(name)) return f[0].toLowerCase();
            }
        }
        return null;
    }

    static String hex(byte[] b) {
        StringBuilder sb = new StringBuilder();
        for (byte x : b) sb.append(String.format("%02x", x & 0xff));
        return sb.toString();
    }
}
