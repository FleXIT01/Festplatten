package io.github.flexit01.fpt;

import android.content.Context;
import android.content.SharedPreferences;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;

/** Zuletzt verwendete fpt-Verbindungen (neueste zuerst, höchstens 6, je Rechner eine). */
final class Store {
    static final class Entry {
        String url, host;
        long time;
    }

    private Store() { }

    private static SharedPreferences prefs(Context c) {
        return c.getSharedPreferences("fpt", Context.MODE_PRIVATE);
    }

    static List<Entry> list(Context c) {
        List<Entry> out = new ArrayList<Entry>();
        try {
            JSONArray a = new JSONArray(prefs(c).getString("links", "[]"));
            for (int i = 0; i < a.length(); i++) {
                JSONObject o = a.getJSONObject(i);
                Entry e = new Entry();
                e.url = o.getString("url");
                e.host = o.getString("host");
                e.time = o.optLong("time");
                out.add(e);
            }
        } catch (Exception ignored) {
        }
        return out;
    }

    static void remember(Context c, Link l) {
        List<Entry> old = list(c);
        JSONArray a = new JSONArray();
        try {
            JSONObject n = new JSONObject();
            n.put("url", l.url).put("host", l.host).put("time", System.currentTimeMillis());
            a.put(n);
            for (Entry e : old) {
                if (e.host.equals(l.host) || a.length() >= 6) continue;
                a.put(new JSONObject().put("url", e.url).put("host", e.host).put("time", e.time));
            }
        } catch (Exception ignored) {
        }
        prefs(c).edit().putString("links", a.toString()).apply();
    }

    static void forget(Context c, String host) {
        JSONArray a = new JSONArray();
        try {
            for (Entry e : list(c)) {
                if (!e.host.equals(host)) a.put(new JSONObject().put("url", e.url).put("host", e.host).put("time", e.time));
            }
        } catch (Exception ignored) {
        }
        prefs(c).edit().putString("links", a.toString()).apply();
    }
}
