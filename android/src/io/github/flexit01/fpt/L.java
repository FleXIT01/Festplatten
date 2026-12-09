package io.github.flexit01.fpt;

import java.util.Locale;

/** Texte: Deutsch auf deutschsprachigen Geräten, sonst Englisch. */
final class L {
    private L() { }

    static boolean de() {
        return "de".equals(Locale.getDefault().getLanguage());
    }

    static String t(String de, String en) {
        return de() ? de : en;
    }
}
