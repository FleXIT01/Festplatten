package fleet

// openAPI beschreibt die Schnittstelle der Zentrale (OpenAPI 3.0). Wird unter /api/openapi.json
// ausgeliefert; ein Test prüft, dass es gültiges JSON ist und alle Pfade wirklich bedient werden.
const openAPI = `{
  "openapi": "3.0.3",
  "info": {
    "title": "fpt Zentrale",
    "version": "2",
    "description": "Schnittstelle der Zentrale des Festplatten-Toolkits (fpt fleet server): Löschzertifikate abfragen, Aufträge anlegen, laufende Löschungen ansehen, Zertifikate und Fortschritt melden.\n\nAnmeldung: Kopf 'Authorization: Bearer fptk_…' (API-Schlüssel eines Benutzers, fpt fleet benutzer NAME --api-schluessel) oder 'X-FPT-Token' (Zugangsschlüssel). Jeder Benutzer sieht nur die Kunden, die ihm zugeordnet sind.\n\nRollen: verwaltung (alles), techniker (ansehen, melden, Aufträge anlegen), lesen (ansehen, exportieren), melden (nur Zertifikate und Fortschritt melden).\n\nWebhooks: Bei jedem neu empfangenen Zertifikat POST an die eingerichtete Adresse mit JSON {ereignis, zeit, eintrag, zertifikat}; Kopf 'X-FPT-Signatur: sha256=<HMAC-SHA256 des Inhalts mit dem Geheimnis des Webhooks>'."
  },
  "components": {
    "securitySchemes": {
      "bearer": {"type": "http", "scheme": "bearer"},
      "token": {"type": "apiKey", "in": "header", "name": "X-FPT-Token"}
    },
    "parameters": {
      "kunde": {"name": "kunde", "in": "query", "schema": {"type": "string"}, "description": "Kunde (genau)"},
      "auftrag": {"name": "auftrag", "in": "query", "schema": {"type": "string"}, "description": "Auftragsnummer"},
      "ergebnis": {"name": "ergebnis", "in": "query", "schema": {"type": "string", "enum": ["ERFOLGREICH", "FEHLGESCHLAGEN"]}},
      "von": {"name": "von", "in": "query", "schema": {"type": "string", "format": "date"}, "description": "Empfangen ab (JJJJ-MM-TT)"},
      "bis": {"name": "bis", "in": "query", "schema": {"type": "string", "format": "date"}, "description": "Empfangen bis einschließlich"},
      "q": {"name": "q", "in": "query", "schema": {"type": "string"}, "description": "Suchtext: Seriennummer, Inventarnummer, Modell, Rechner, Bearbeiter"}
    },
    "schemas": {
      "Fehler": {"type": "object", "properties": {"fehler": {"type": "string"}}},
      "Eintrag": {"type": "object", "properties": {
        "empfangen": {"type": "string", "format": "date-time"}, "id": {"type": "string"}, "art": {"type": "string"},
        "modell": {"type": "string"}, "seriennr": {"type": "string"}, "groesse": {"type": "integer"},
        "ergebnis": {"type": "string"}, "verfahren": {"type": "string"}, "rechner": {"type": "string"},
        "bearbeiter": {"type": "string"}, "kunde": {"type": "string"}, "inventarnr": {"type": "string"},
        "schluessel": {"type": "string", "description": "Fingerabdruck des Signaturschlüssels"},
        "zugang": {"type": "string"}, "auftrag": {"type": "string"}, "von": {"type": "string"},
        "rechner_hersteller": {"type": "string"}, "rechner_modell": {"type": "string"}, "rechner_seriennr": {"type": "string"}}},
      "Auftrag": {"type": "object", "properties": {
        "id": {"type": "string"}, "kunde": {"type": "string"}, "bezeichnung": {"type": "string"}, "notiz": {"type": "string"},
        "erwartet": {"type": "integer"}, "angelegt": {"type": "string", "format": "date-time"}, "von": {"type": "string"},
        "gemeldet": {"type": "integer"}, "erfolgreich": {"type": "integer"}}},
      "Fortschritt": {"type": "object", "required": ["station", "geraet"], "properties": {
        "station": {"type": "string"}, "geraet": {"type": "string"}, "modell": {"type": "string"}, "seriennr": {"type": "string"},
        "kunde": {"type": "string"}, "auftrag": {"type": "string"}, "schritt": {"type": "string"},
        "erledigt": {"type": "integer"}, "gesamt": {"type": "integer"}, "rate": {"type": "number"}, "rest_s": {"type": "integer"},
        "zustand": {"type": "string", "enum": ["laeuft", "fertig", "fehler"]}, "aktualisiert": {"type": "string", "format": "date-time"}}}
    }
  },
  "security": [{"bearer": []}, {"token": []}],
  "paths": {
    "/api/v1/ich": {"get": {"summary": "Wer bin ich (Name, Rolle, Kunden)", "responses": {"200": {"description": "Zugang"}, "401": {"description": "nicht angemeldet"}}}},
    "/api/v1/zertifikate": {"get": {"summary": "Zertifikate suchen und filtern",
      "parameters": [{"$ref": "#/components/parameters/kunde"}, {"$ref": "#/components/parameters/auftrag"}, {"$ref": "#/components/parameters/ergebnis"},
        {"$ref": "#/components/parameters/von"}, {"$ref": "#/components/parameters/bis"}, {"$ref": "#/components/parameters/q"},
        {"name": "limit", "in": "query", "schema": {"type": "integer", "default": 1000, "maximum": 10000}},
        {"name": "offset", "in": "query", "schema": {"type": "integer", "default": 0}}],
      "responses": {"200": {"description": "Treffer, neueste zuerst", "content": {"application/json": {"schema": {"type": "object", "properties": {
        "anzahl": {"type": "integer"}, "offset": {"type": "integer"}, "eintraege": {"type": "array", "items": {"$ref": "#/components/schemas/Eintrag"}}}}}}}}}},
    "/api/v1/zertifikate/{id}": {"get": {"summary": "Signiertes Zertifikat (JSON, mit fpt cert verify prüfbar); mit Endung .pdf als PDF",
      "parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}],
      "responses": {"200": {"description": "Zertifikat"}, "404": {"description": "nicht gefunden oder fremder Kunde"}}}},
    "/api/v1/auftraege": {
      "get": {"summary": "Aufträge mit Zählern", "responses": {"200": {"description": "Liste", "content": {"application/json": {"schema": {"type": "array", "items": {"$ref": "#/components/schemas/Auftrag"}}}}}}},
      "post": {"summary": "Auftrag anlegen (verwaltung, techniker)", "requestBody": {"required": true, "content": {"application/json": {"schema": {"type": "object", "required": ["kunde"], "properties": {
        "kunde": {"type": "string"}, "bezeichnung": {"type": "string"}, "notiz": {"type": "string"}, "erwartet": {"type": "integer"}}}}}},
        "responses": {"201": {"description": "angelegt", "content": {"application/json": {"schema": {"$ref": "#/components/schemas/Auftrag"}}}}, "403": {"description": "Rolle oder Kunde nicht erlaubt"}}}},
    "/api/v1/laufend": {"get": {"summary": "Laufende und kürzlich beendete Löschungen", "responses": {"200": {"description": "Liste", "content": {"application/json": {"schema": {"type": "array", "items": {"$ref": "#/components/schemas/Fortschritt"}}}}}}}},
    "/api/v1/meldungen": {"post": {"summary": "Signiertes Löschzertifikat melden (wie fpt wipe --report); Kopf X-FPT-Auftrag ordnet es einem Auftrag zu",
      "requestBody": {"required": true, "content": {"application/json": {"schema": {"type": "object"}}}},
      "responses": {"200": {"description": "gespeichert"}, "401": {"description": "Zugangsschlüssel falsch"}, "403": {"description": "fremder Kunde"}, "422": {"description": "Signatur ungültig oder Auftrag passt nicht"}}}},
    "/api/v1/fortschritt": {"post": {"summary": "Fortschritt einer Löschung melden (Live-Ansicht)",
      "requestBody": {"required": true, "content": {"application/json": {"schema": {"$ref": "#/components/schemas/Fortschritt"}}}},
      "responses": {"200": {"description": "ok"}, "400": {"description": "ungültig"}}}},
    "/api/v1/bericht.pdf": {"get": {"summary": "Sammel-PDF (Löschnachweis) mit denselben Filtern",
      "parameters": [{"$ref": "#/components/parameters/kunde"}, {"$ref": "#/components/parameters/auftrag"}, {"$ref": "#/components/parameters/von"}, {"$ref": "#/components/parameters/bis"}, {"$ref": "#/components/parameters/q"}],
      "responses": {"200": {"description": "PDF", "content": {"application/pdf": {}}}}}},
    "/api/v1/protokoll": {"get": {"summary": "Protokoll (wer hat was wann getan) mit Prüfung der Hash-Kette (nur verwaltung)", "responses": {"200": {"description": "Protokoll"}, "403": {"description": "nur verwaltung"}}}}
  }
}`
