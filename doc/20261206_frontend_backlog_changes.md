# Frontend-Anpassungen zur Backlog-Liste (Alex-Club)

Dieses Dokument beschreibt alle Backend-Änderungen aus der Backlog-Liste (`backlog.txt`), die das Frontend betreffen,
und was im Frontend umgesetzt werden muss. Es wird mit jedem umgesetzten Backlog-Punkt fortgeschrieben.

## Übersicht

| # | Backlog-Punkt | Backend-Status | Frontend-Aufwand |
|---|---|---|---|
| 7 | Verständliche Fehlermeldungen | ✅ umgesetzt | **erforderlich** – neues JSON-Fehlerformat auswerten |
| 6 | Kein Einzug bei ausgetretenen und Ehrenmitgliedern | ✅ umgesetzt | optional – nur Hinweistext |
| 1 | Mitgliedersuche | ✅ umgesetzt | Suchfeld in der Mitgliederliste |
| 2 | Mitgliedsnummer automatisch vergeben | ✅ umgesetzt | Formular: Nummer vorschlagen / leer lassen |
| 4 | Zentrale Beitragsgruppen | ✅ umgesetzt | **erforderlich** – Verwaltungsseite Beitragsgruppen, Auswahl im Mitgliedsformular |
| 3 | Beitragszahler (Referenzperson) | ✅ umgesetzt | **erforderlich** – Auswahl „Beitrag zahlt“ im Mitgliedsformular |
| 5 | Zentrale Fälligkeit pro Verein | ✅ umgesetzt | **erforderlich** – Einstellung Fälligkeit, SEPA-Seite (Historie, Storno, Nachzug) |

> **Wichtig für alle Formulare „Mitglied bearbeiten“:** `PUT /api/v1/members/{id}` überschreibt alle Felder.
> Die neuen Felder `fee_group_id` und `fee_payer_member_id` müssen deshalb immer mitgeschickt werden
> (aus den geladenen Mitgliedsdaten übernehmen), sonst werden sie auf „leer“ gesetzt.

---

## 7. Verständliche Fehlermeldungen

### 7.1 Neues, einheitliches Fehlerformat (Breaking Change)

**Alle** Endpunkte liefern Fehler (HTTP-Status ≥ 400) jetzt als JSON statt als Klartext.
Das gilt auch für Endpunkte, die im Erfolgsfall eine Datei liefern (PDF, CSV, ZIP).

```json
{
  "error": "Ungültiger Familienstand. Erlaubt sind: ledig (single), verheiratet (married), geschieden (divorced), verwitwet (widowed).",
  "code": "invalid_value",
  "field": "marital_status"
}
```

| Feld | Typ | Beschreibung |
|---|---|---|
| `error` | `string` | Meldung, die direkt angezeigt werden kann. Immer vorhanden. |
| `code` | `string` | Maschinenlesbarer Fehlercode (siehe 7.2). Immer vorhanden. |
| `field` | `string?` | Betroffenes Request-Feld (JSON-Name, z. B. `marital_status`), falls eindeutig. |
| `details` | `{ field?: string; message: string }[]?` | Liste mehrerer Probleme (z. B. bei Validierung). |

```typescript
export interface ApiFieldError {
  field?: string;
  message: string;
}

export interface ApiError {
  error: string;
  code: ApiErrorCode;
  field?: string;
  details?: ApiFieldError[];
}

export type ApiErrorCode =
  | 'bad_request' | 'validation_error' | 'unauthorized' | 'forbidden' | 'not_found'
  | 'conflict' | 'duplicate' | 'invalid_value' | 'required' | 'reference_error'
  | 'in_use' | 'rate_limited' | 'internal_error';
```

### 7.2 Fehlercodes und HTTP-Status

| `code` | HTTP | Bedeutung |
|---|---|---|
| `validation_error` | 400 | Eingabeprüfung fehlgeschlagen; Einzelfehler in `details` (bei genau einem Fehler zusätzlich `field`). |
| `invalid_value` | 400 | Ein Feld hat einen unzulässigen Wert / ein ungültiges Format. |
| `required` | 400 | Pflichtfeld fehlt. |
| `reference_error` | 400 | Ein verknüpfter Datensatz (z. B. Bankkonto) existiert nicht. |
| `bad_request` | 400 | Sonstige ungültige Anfrage (z. B. kaputtes JSON). |
| `unauthorized` | 401 | Nicht angemeldet / Token ungültig. |
| `forbidden` | 403 | Keine Berechtigung. |
| `not_found` | 404 | Datensatz nicht gefunden. |
| `duplicate` | 409 | Wert bereits vergeben (z. B. Mitgliedsnummer, IBAN, E-Mail). |
| `in_use` | 409 | Datensatz wird noch verwendet und kann nicht gelöscht werden. |
| `conflict` | 409 | Sonstiger Konflikt. |
| `rate_limited` | 429 | Zu viele Anfragen; Header `Retry-After` beachten. |
| `internal_error` | 5xx | Interner Fehler. Die Meldung enthält **keine** technischen Details mehr (diese stehen nur im Server-Log). |

**Geänderte Statuscodes:** Datenbank-Regelverletzungen (z. B. doppelte Mitgliedsnummer, ungültiger Auswahlwert),
die bisher als `500` zurückkamen, liefern jetzt `400` bzw. `409`.

### 7.3 Empfohlene Umsetzung im Frontend

Zentral im HTTP-Client (z. B. Axios-Interceptor oder `fetch`-Wrapper) auswerten:

```typescript
export async function toApiError(response: Response): Promise<ApiError> {
  try {
    const text = await response.text();          // funktioniert auch bei responseType 'blob'
    const body = JSON.parse(text);
    if (body && typeof body.error === 'string') return body as ApiError;
  } catch { /* kein JSON */ }
  return { error: `Unerwarteter Fehler (${response.status})`, code: 'internal_error' };
}
```

- **Anzeige:** `error` als Meldung anzeigen. Den Präfix „Fehler beim Speichern: …“ kann man beibehalten,
  der Statuscode in Klammern sollte entfallen.
- **Formulare:** Wenn `details` vorhanden ist, jede Meldung am Eingabefeld `details[i].field` anzeigen.
  Ist nur `field` gesetzt, die Meldung an diesem Feld anzeigen. Einträge ohne `field` als allgemeine Meldung.
- **Datei-Downloads (PDF/CSV/ZIP):** Bei `responseType: 'blob'` liefert ein Fehler einen JSON-Blob →
  `await blob.text()` und dann wie oben parsen.
- **Hinweis:** Bei Endpunkten außerhalb der Mitgliederverwaltung ist der Text in `error` teilweise noch englisch
  (z. B. `"Forbidden"`). Das Format ist aber überall gleich; die Texte werden schrittweise eingedeutscht.

### 7.4 Mitglied anlegen / ändern (`POST /api/v1/members`, `PUT /api/v1/members/{id}`)

Die Eingaben werden jetzt **vor** dem Speichern geprüft. Alle Fehler werden auf einmal zurückgegeben:

```json
{
  "error": "Bitte überprüfen Sie Ihre Eingaben.",
  "code": "validation_error",
  "details": [
    { "field": "first_name", "message": "Vorname ist ein Pflichtfeld." },
    { "field": "marital_status", "message": "Ungültiger Familienstand. Erlaubt sind: ledig (single), verheiratet (married), geschieden (divorced), verwitwet (widowed)." },
    { "field": "fee_maturity", "message": "Fälligkeitsdatum hat ein ungültiges Format (erwartet JJJJ-MM-TT)." }
  ]
}
```

**Leere Auswahlfelder:** Leere Strings (`""`) gelten jetzt als „nicht angegeben“:
- `salutation`, `marital_status`, `gender`, `member_until` werden als `null` gespeichert,
- `payment_method`, `fee_period`, `fee_assignment`, `fee_label`, `fee_type`, `fee_maturity`, `fee_starts_at`,
  `mandate_granted_at`, `fee_group_id`, `fee_payer_member_id` verhalten sich, als wären sie nicht gesendet worden
  (bisheriger Wert bzw. Standardwert).

**Unverändert zurückschicken ist erlaubt:** Das Frontend kann die Daten aus `GET /members/{id}` 1:1 an
`PUT /members/{id}` zurückschicken. Bei Mitgliedern ohne Beitragsdatensatz (`fee_amount: 0`, `payment_method: ""`)
wird dabei kein Beitrag angelegt und auch keine Zahlungsart verlangt. Das gilt auch, wenn eine Beitragsgruppe
gesetzt ist, denn der Betrag kommt dann aus der Gruppe.

Das war die Ursache der Meldung `members_marital_status_check` aus dem Backlog. Ein „Bitte wählen“-Eintrag
mit Wert `""` oder `null` ist damit zulässig.

**Pflichtfelder und erlaubte Werte:**

| Feld | Anlegen | Ändern | Erlaubte Werte |
|---|---|---|---|
| `member_number` | optional (leer = automatisch, siehe Punkt 2) | Pflicht | nicht leer, im Verein eindeutig |
| `first_name`, `last_name` | Pflicht | Pflicht | nicht leer |
| `status` | Pflicht | Pflicht | `active`, `passive`, `honorary`, `inactive` |
| `birth_date`, `joined_at` | Pflicht | optional | `YYYY-MM-DD` |
| `street_house_number`, `postal_code`, `city` | Pflicht | optional | nicht leer |
| `gender` | optional | optional | `unknown`, `m`, `f`, `d` |
| `salutation` | optional | optional | `mr`, `ms`, `div`, `company` |
| `marital_status` | optional | optional | `single`, `married`, `divorced`, `widowed` |
| `member_until`, `mandate_granted_at`, `fee_maturity`, `fee_starts_at` | optional | optional | `YYYY-MM-DD` |
| `payment_method` | optional | optional | `sepa`, `invoice`, `transfer`, `cash` |
| `fee_period` | optional | optional | `monthly`, `quarterly`, `half_yearly`, `yearly` |
| `fee_assignment` | optional | optional | `1_ideel`, `2_vermoegen`, `3_zweckbetrieb`, `4_wirtschaft`, `9_sammelposten` |
| `fee_amount` | optional | optional | ≥ 0 (wird bei gesetzter Beitragsgruppe ignoriert) |
| `fee_group_id` | optional | optional | ID einer Beitragsgruppe des Vereins (Punkt 4) |
| `fee_payer_member_id` | optional | optional | ID eines Mitglieds des Vereins (Punkt 3) |

> Neu: Ein ungültiges `member_until` wurde bisher stillschweigend ignoriert, jetzt kommt eine Fehlermeldung.

**Typische weitere Meldungen:**

| Situation | HTTP | `code` | `field` |
|---|---|---|---|
| Mitgliedsnummer bereits vergeben | 409 | `duplicate` | `member_number` |
| IBAN hat ungültiges Format | 400 | `invalid_value` | `iban` |
| Vereinskonto (`assigned_club_bank_id`, `creditor_account_id`) gehört nicht zum Verein / existiert nicht | 400 | `validation_error` | jeweiliges Feld |
| Mitglied nicht gefunden | 404 | `not_found` | – |

### 7.5 SEPA-Lastschrift erzeugen (`POST /api/v1/finance/sepa-xml`) – geändertes Format

Fehlende Mandatsdaten wurden bisher als `details: string[]` geliefert. Jetzt sind es Objekte wie überall:

```json
{
  "error": "Die Lastschriftdatei kann nicht erstellt werden, da bei einigen Mitgliedern Mandatsdaten fehlen.",
  "code": "validation_error",
  "details": [
    { "field": "mandate_reference", "message": "Mandatsreferenz fehlt bei Max Mustermann." },
    { "field": "mandate_granted_at", "message": "Datum der Mandatserteilung fehlt bei Erika Musterfrau." }
  ]
}
```

### 7.6 Mitglieder-Import (`POST /api/v1/members/import`)

Format der Antwort unverändert (`errors: string[]`). Die Zeilenfehler enthalten statt der rohen Datenbankmeldung
jetzt eine verständliche Meldung, z. B. `Line 5: Database error creating member: Diese Mitgliedsnummer ist in diesem Verein bereits vergeben.`

---

## 6. Kein Einzug bei ausgetretenen und Ehrenmitgliedern

Betrifft `GET /api/v1/finance/sepa-members` (Vorschau) und `POST /api/v1/finance/sepa-xml` (Datei).
Die Erweiterungen der Vorschau durch die Punkte 3 und 5 sind in Abschnitt 5 beschrieben.

Folgende Mitglieder werden beim Lastschrifteinzug **nicht mehr** berücksichtigt:

- Ehrenmitglieder (`honorary = true` **oder** `status = "honorary"`),
- inaktive/ausgetretene Mitglieder (`status = "inactive"`),
- Mitglieder, deren Austrittsdatum (`member_until`) **vor** dem Ausführungsdatum liegt,
- archivierte Mitglieder.

Passive Mitglieder (`status = "passive"`) zahlen weiterhin.

> Ist ein **Beitragszahler** (Punkt 3) selbst Ehrenmitglied oder ausgetreten, entfällt nur sein eigener Beitrag.
> Die Beiträge der mit ihm verknüpften Mitglieder werden weiterhin über sein Konto eingezogen.

**Frontend (optional):**
- In der SEPA-Vorschau einen Hinweis anzeigen, z. B. „Ehrenmitglieder, inaktive und ausgetretene Mitglieder werden nicht eingezogen.“
- Wenn keine Beiträge fällig sind, liefert `POST /sepa-xml` `404` mit
  `{"error": "Zum gewählten Ausführungsdatum sind keine Beiträge per Lastschrift fällig.", "code": "not_found"}` → als Info-Meldung anzeigen.

---

## 1. Mitgliedersuche

`GET /api/v1/members` hat einen neuen, optionalen Query-Parameter `q`. Ohne `q` (oder mit leerem `q`)
ist das Verhalten unverändert: Es werden alle Mitglieder geliefert. Die Antwortstruktur ist identisch.

```
GET /api/v1/members?q=muster%20berlin
```

**Suchlogik:**
- `q` wird an Leerzeichen in Suchbegriffe zerlegt. **Jeder** Begriff muss vorkommen (UND-Verknüpfung).
- Groß-/Kleinschreibung wird ignoriert, Teilwörter werden gefunden (`must` findet `Mustermann`).
- Durchsucht werden: Mitgliedsnummer, Vorname, Nachname, Straße & Hausnummer, PLZ, Ort, E-Mail,
  Telefon 1, Telefon 2, Mobil.
- Beispiele: `max muster` findet „Max Mustermann“ (auch `muster max`), `0042` findet `26-021-0042`,
  `12345 berlin` findet alle Mitglieder aus 12345 Berlin.
- Sortierung wie bisher nach Nachname, Vorname.

**Frontend:**
- Suchfeld oberhalb der Mitgliederliste. Die Anfrage mit kurzer Verzögerung senden (Debounce ca. 300 ms),
  nicht bei jedem Tastendruck.
- Den Suchbegriff URL-kodieren (`encodeURIComponent`).
- Wenn die Liste ohnehin vollständig geladen ist, kann alternativ auch clientseitig gefiltert werden.
  Der Server-Parameter ist vor allem für große Vereine und für spätere Auswahllisten gedacht,
  z. B. die Auswahl der Referenzperson bei Punkt 3.

```typescript
export function searchMembers(query: string): Promise<Member[]> {
  const params = query.trim() ? `?q=${encodeURIComponent(query.trim())}` : '';
  return api.get<Member[]>(`/api/v1/members${params}`);
}
```

---

## 2. Mitgliedsnummer automatisch vergeben

**Format:** Die Mitgliedsnummer besteht aus einem festen Präfix, z. B. die Vereinsnummern beim Kreisverband
(`26-021-`), und einer laufenden Nummer mit führenden Nullen. Das Backend sucht die höchste laufende Nummer
und zählt sie um 1 hoch: `26-021-0042` → `26-021-0043`.

- Präfix und Anzahl der Stellen werden von den bereits vergebenen Nummern übernommen.
- Gibt es mehrere Präfixe, gilt das am häufigsten verwendete. Einzelne abweichende Nummern ändern das Schema nicht.
- Hat ein Verein noch keine Mitglieder mit Nummer, lautet der Vorschlag `<Vereinsnummer>-0001`
  bzw. `0001`, wenn keine Vereinsnummer hinterlegt ist.

### 2.1 Neuer Endpunkt: Vorschlag für die nächste Nummer

```
GET /api/v1/members/next-number
Headers: Authorization, X-Club-ID
Berechtigung: members:write
```

```json
{ "member_number": "26-021-0043" }
```

Die Nummer wird dabei **nicht reserviert**, sie ist nur ein Vorschlag.

### 2.2 Mitglied anlegen ohne Nummer

Wird bei `POST /api/v1/members` das Feld `member_number` leer gelassen (`""` oder weggelassen), vergibt das
Backend die nächste Nummer beim Speichern selbst. Gleichzeitige Anlagen bekommen dabei keine doppelten Nummern.
Die vergebene Nummer steht in der Antwort (`member_number`).

Wird eine Nummer mitgeschickt, wird sie wie bisher übernommen. Ist sie bereits vergeben, kommt
`409` mit `code: "duplicate"` und `field: "member_number"`.

Beim **Ändern** (`PUT /api/v1/members/{id}`) ist `member_number` jetzt Pflicht. Eine leere Nummer ergibt
`400` mit `field: "member_number"`.

### 2.3 Empfohlene Umsetzung im Formular „Neues Mitglied“

1. Beim Öffnen des Formulars `GET /members/next-number` aufrufen und den Wert als **Platzhalter**
   (grauer Hinweistext) im Feld Mitgliedsnummer anzeigen, z. B. „wird automatisch vergeben (26-021-0043)“.
2. Lässt der Anwender das Feld leer, `member_number: ""` senden. Das Backend vergibt die Nummer beim Speichern.
   So gibt es keine Konflikte, wenn zwei Personen gleichzeitig Mitglieder anlegen.
3. Gibt der Anwender selbst eine Nummer ein, wird diese verwendet.
4. Nach dem Speichern die Nummer aus der Antwort anzeigen, z. B. „Mitglied 26-021-0043 wurde angelegt“.

> Den Vorschlag nicht als Feldwert vorbelegen. Sonst wird er bei gleichzeitiger Anlage durch zwei Anwender
> doppelt gesendet, und der zweite bekommt den Fehler „Mitgliedsnummer bereits vergeben“.

---

## 4. Zentrale Beitragsgruppen

Beiträge werden zentral als Beitragsgruppen gepflegt und den Mitgliedern zugeordnet.
Alle Beiträge sind **jährlich**. Für jeden bestehenden und jeden neu angelegten Verein werden diese Gruppen
automatisch angelegt (danach frei änderbar):

| Bezeichnung | Betrag | Alter |
|---|---|---|
| Schüler/Jugendliche | 20 € | 12–16 |
| Junioren/Azubis/Studenten | 30 € | 17–25 |
| Erwachsene | 65 € | ab 26 |
| Ehepaare | 110 € | – |

### 4.1 Endpunkte

| Methode | URL | Berechtigung | Beschreibung |
|---|---|---|---|
| `GET` | `/api/v1/fee-groups` | `members:read` | Alle Gruppen (sortiert nach `sort_order`, Name) |
| `POST` | `/api/v1/fee-groups` | `finance:write` | Gruppe anlegen → `201` |
| `PUT` | `/api/v1/fee-groups/{id}` | `finance:write` | Gruppe ändern (alle Felder senden) |
| `DELETE` | `/api/v1/fee-groups/{id}` | `finance:delete` | Gruppe löschen → `204`; `409 in_use`, wenn noch Mitglieder zugeordnet sind |

```typescript
export interface FeeGroup {
  id: string;
  name: string;              // Pflicht, im Verein eindeutig (sonst 409 duplicate)
  description: string | null;
  amount: number;            // Jahresbetrag in €, Pflicht, >= 0
  assignment: string;        // Mittelzuordnung, Standard '1_ideel'
  min_age: number | null;    // nur Information / Vorschlag
  max_age: number | null;
  is_active: boolean;        // Standard true; inaktive Gruppen nicht mehr zur Auswahl anbieten
  sort_order: number;        // Standard 0
}
```

Request für `POST`/`PUT`: dieselben Felder ohne `id`. Erforderlich sind nur `name` und `amount`.

### 4.2 Frontend

- **Neue Seite „Beitragsgruppen“** (z. B. unter Finanzen/Einstellungen): Liste mit Anlegen, Bearbeiten, Löschen.
  Eine Gruppe, die noch Mitgliedern zugeordnet ist, kann nicht gelöscht werden. Dann die Meldung anzeigen
  und als Alternative „Deaktivieren“ (`is_active: false`) anbieten.
- **Mitgliedsformular, Bereich Beitrag:** Auswahlliste „Beitragsgruppe“ (`fee_group_id`) mit den aktiven Gruppen,
  Anzeige „Name – Betrag €“. Zusätzlich die Option „Keine Gruppe (individueller Betrag)“ mit Wert `null`.
  - Ist eine Gruppe gewählt, `fee_amount` ausblenden oder schreibgeschützt mit dem Gruppenbetrag anzeigen.
    Das Backend übernimmt Betrag und Mittelzuordnung aus der Gruppe.
  - Ohne Gruppe bleibt das Feld `fee_amount` wie bisher.
  - **Vorschlag nach Alter (optional, nur im Frontend):** Aus `birth_date` das Alter berechnen und die erste
    aktive Gruppe mit `min_age <= Alter <= max_age` vorauswählen. Leere Grenzen gelten als offen. Gruppen
    ohne Altersangaben (z. B. Ehepaare) werden nicht automatisch vorgeschlagen.
- **Mitgliedsdaten (`GET /members/{id}` u. a.) enthalten neu:** `fee_group_id`, `fee_group_name`, `fee_group_amount`
  (oder `null`, wenn keine Gruppe gesetzt ist).
- **Änderungen am Gruppenbetrag** wirken ab dem nächsten Einzug für alle Mitglieder der Gruppe.

---

## 3. Beitragszahler (Referenzperson)

Ein Mitglied kann ein anderes Mitglied als **Beitragszahler** haben (`fee_payer_member_id`). Beim Lastschrifteinzug
entsteht dann **eine** Buchung auf das Konto und Mandat des Zahlers. Betrag = eigener Beitrag des Zahlers + Beiträge
aller verknüpften Mitglieder. Der Verwendungszweck enthält die Namen, z. B.
`Mitgliedsbeitrag 2027: Max Mustermann, Tim Mustermann`. In der SEPA-Datei wird er auf 140 Zeichen gekürzt.

**Regeln (werden vom Backend geprüft, Fehler mit `field: "fee_payer_member_id"`):**
- Der Zahler muss ein Mitglied desselben Vereins sein, nicht das Mitglied selbst.
- **Keine Ketten:** Ein Mitglied, das selbst über einen Zahler zahlt, kann nicht als Zahler gewählt werden.
  Ein Mitglied, das bereits für andere zahlt, kann keinen eigenen Zahler bekommen.
- Verknüpfte Mitglieder brauchen **kein eigenes Konto und keine Zahlungsart**. Zahlungsart und Mandat des Zahlers gelten.
- Wird der Zahler gelöscht, ist die Verknüpfung bei den anderen Mitgliedern automatisch aufgehoben.

**Ehepaare:** Partner A bekommt die Gruppe „Ehepaare“ (110 €). Partner B wird mit A als Zahler verknüpft und
bekommt **keine** Beitragsgruppe und keinen eigenen Betrag (0 €). Familien werden genauso abgebildet: Kinder bekommen
ihre Gruppe (z. B. Schüler) und den Elternteil als Zahler.

### 3.1 Mitgliedsdaten

Neu in der Antwort von `GET /members/{id}`, `POST /members` und `PUT /members/{id}`:

```typescript
export interface MemberFeeExtension {
  fee_group_id: string;         // "" = keine Gruppe
  fee_group_name: string;
  fee_group_amount: number | null;
  fee_payer_member_id: string;  // "" = zahlt selbst
  fee_payer_name: string;       // "Vorname Nachname" des Zahlers
  fee_dependants: {             // Mitglieder, deren Beiträge dieses Mitglied zahlt
    id: string; member_number: string; first_name: string; last_name: string;
  }[];
}
```

`GET /members` (Liste) enthält zusätzlich `fee_group_id` und `fee_payer_member_id` (UUID-String oder `null`).

### 3.2 Frontend

- **Mitgliedsformular, Bereich Beitrag:** Auswahlfeld „Beitrag zahlt“ mit den Optionen „selbst“ (`null`) oder ein
  anderes Mitglied. Für die Auswahl eignet sich eine Suche über `GET /members?q=…` (Punkt 1).
  Mitglieder, die selbst einen Zahler haben, sollten nicht angeboten werden.
- Ist ein Zahler gewählt: Bankverbindung, SEPA-Mandat und Zahlungsart ausblenden oder als „über Zahler“ kennzeichnen.
- Bei einem Zahler die Liste `fee_dependants` anzeigen („Zahlt auch für: Erika Mustermann, Tim Mustermann“),
  am besten mit Link auf das jeweilige Mitglied. Solange diese Liste nicht leer ist, das Feld „Beitrag zahlt“
  für dieses Mitglied sperren.

---

## 5. Zentrale Fälligkeit, Einzugshistorie und Nachzüge

### 5.1 Fälligkeit pro Verein

Die Fälligkeit (Tag und Monat) wird einmal pro Verein eingestellt und gilt jedes Jahr für alle Mitglieder.

| Methode | URL | Berechtigung | Body / Antwort |
|---|---|---|---|
| `GET` | `/api/v1/finance/fee-settings` | `finance:read` | `{ "due_month": 3, "due_day": 1 }` bzw. beide `null`, wenn nicht eingestellt |
| `PUT` | `/api/v1/finance/fee-settings` | `finance:write` | `{ "due_month": 3, "due_day": 1 }` → gespeicherte Werte |
| `DELETE` | `/api/v1/finance/fee-settings` | `finance:write` | Einstellung entfernen → `204` |

`due_day` darf höchstens so groß sein wie die Tage des Monats. Der 29.02. ist erlaubt und gilt in anderen Jahren als 28.02.

**Welche Fälligkeit gilt für ein Mitglied?**
1. Liegt die individuelle Fälligkeit am Mitglied (`fee_maturity`) **im Beitragsjahr**, gilt sie. Das ist die Ausnahme,
   z. B. ein späterer Einzug für ein bestimmtes Mitglied.
2. Sonst gilt die zentrale Fälligkeit des Vereins.
3. Ohne zentrale Einstellung gilt wie bisher `fee_maturity`.

Mitglieder, die erst **nach** dem Beitragsjahr eintreten (`joined_at` nach dem 31.12.), werden für dieses Jahr nicht belastet.

**Frontend:**
- Einstellung „Fälligkeit der Mitgliedsbeiträge“ (Tag + Monat), z. B. auf der Seite Beitragsgruppen.
- Im Mitgliedsformular `fee_maturity` als optionale **abweichende** Fälligkeit beschriften
  („leer lassen = zentrale Fälligkeit“).

### 5.2 Einzugshistorie – kein doppelter Einzug

Beim Erzeugen der SEPA-Datei speichert das Backend für jedes Mitglied den Einzug für das **Beitragsjahr**.
Ein bereits eingezogener Beitrag ist danach nicht mehr fällig. Ein zweiter Export für dasselbe Jahr enthält
diese Mitglieder nicht mehr.
Zusätzlich wird das Mandat des Zahlers von Erstlastschrift (`first` → `FRST`) auf Folgelastschrift
(`followup` → `RCUR`) umgestellt. Das bleibt beim normalen Speichern des Mitglieds erhalten und wird nur bei
neuer IBAN oder neuer Mandatsreferenz wieder auf `first` zurückgesetzt.

### 5.3 SEPA-Vorschau `GET /api/v1/finance/sepa-members` (erweitert)

Query-Parameter:

| Parameter | Pflicht | Beschreibung |
|---|---|---|
| `execution_date` | ja | Ausführungsdatum `YYYY-MM-DD` |
| `fee_year` | nein | Beitragsjahr, Standard = Jahr des Ausführungsdatums (z. B. für einen Nachzug des Vorjahres im Januar) |
| `member_ids` | nein | Kommagetrennte Mitglieds-IDs → nur diese Mitglieder (Nachzug). Ist ein Zahler ausgewählt, sind alle von ihm bezahlten Mitglieder enthalten. |

Antwort: **ein Eintrag pro Buchung (= pro Zahler)**. Neue Felder sind markiert:

```typescript
export interface SepaPreviewEntry {
  member_id: string;           // Zahler
  first_name: string;
  last_name: string;
  amount: number;              // Gesamtbetrag der Buchung
  fee_label: string;           // jetzt = remittance_info
  remittance_info: string;     // NEU: Verwendungszweck
  fee_year: number;            // NEU
  included_members: {          // NEU: enthaltene Beiträge (Zahler zuerst)
    member_id: string; first_name: string; last_name: string; amount: number;
  }[];
  member_iban: string;
  member_bic?: string;
  mandate_reference: string;
  mandate_issued_at: string;
  sequence_type: string;       // 'first' | 'followup' | 'last' (bisher immer 'first')
  target_account_holder: string;
  target_iban: string;
  target_bank_name: string;
}
```

### 5.4 SEPA-Datei erzeugen `POST /api/v1/finance/sepa-xml` (erweitert)

```json
{ "execution_date": "2027-03-15", "fee_year": 2027, "member_ids": ["…"] }
```

`fee_year` und `member_ids` sind optional (Bedeutung wie bei der Vorschau). Die Antwort ist wie bisher die ZIP-Datei.
Neu ist der Header `X-Sepa-Export-Id` mit der ID des gespeicherten Exports (für ein mögliches Storno).

> **Wichtig:** Mit dem Erzeugen der Datei gelten die Beiträge als eingezogen. Vor dem Download im Frontend
> eine Bestätigung anzeigen, z. B. „Die enthaltenen Beiträge werden als eingezogen markiert.“

### 5.5 Export-Historie und Storno

| Methode | URL | Berechtigung | Beschreibung |
|---|---|---|---|
| `GET` | `/api/v1/finance/sepa-exports` | `finance:read` | Liste der Exporte (neueste zuerst) |
| `DELETE` | `/api/v1/finance/sepa-exports/{id}` | `finance:delete` | Export stornieren: Alle enthaltenen Beiträge gelten wieder als offen, Mandate werden auf `first` zurückgesetzt, wenn sie mit `first` eingezogen wurden. `204` |

```typescript
export interface SepaExport {
  id: string;
  execution_date: string;  // YYYY-MM-DD
  fee_year: number;
  transaction_count: number;
  total_amount: number;
  created_at: string;
}
```

Anwendungsfall: Die Datei wurde von der Bank abgelehnt oder nicht eingereicht → Export stornieren und neu erzeugen.

### 5.6 Einzüge pro Mitglied und Nachzug einzelner Beiträge

| Methode | URL | Berechtigung | Beschreibung |
|---|---|---|---|
| `GET` | `/api/v1/finance/fee-collections?fee_year=2027` | `finance:read` | Alle eingezogenen Beiträge eines Jahres (Standard: aktuelles Jahr) |
| `DELETE` | `/api/v1/finance/fee-collections/{id}` | `finance:delete` | Einzelnen Einzug zurücknehmen (z. B. Rücklastschrift) → Beitrag ist wieder offen. `204` |

```typescript
export interface FeeCollection {
  id: string;
  sepa_export_id: string;
  member_id: string;
  member_number: string;
  first_name: string;
  last_name: string;
  payer_member_id: string;
  payer_name: string;
  fee_year: number;
  amount: number;
  sequence_type: string;
  collection_date: string;
}
```

**Ablauf „Beitrag nachträglich einziehen“** (z. B. nach Kontowechsel):
1. Falls der Beitrag bereits als eingezogen gespeichert ist (Rücklastschrift): in der Liste „Einzüge“ den Eintrag
   zurücknehmen (`DELETE /fee-collections/{id}`).
2. Kontodaten im Mitglied korrigieren. Bei neuer IBAN wird das Mandat automatisch wieder Erstlastschrift.
3. Auf der SEPA-Seite das Mitglied auswählen und mit Ausführungsdatum erzeugen:
   Vorschau `GET /sepa-members?execution_date=…&member_ids=<id>`, dann `POST /sepa-xml` mit `member_ids`.

**Vorschlag für die SEPA-Seite im Frontend:**
- Ausführungsdatum (Standard: zentrale Fälligkeit des laufenden Jahres) und optional Beitragsjahr.
- Tabelle der Buchungen aus der Vorschau. Pro Zeile aufklappbar `included_members`, Spalte „Verwendungszweck“.
  Optional Checkboxen zur Auswahl, dann mit `member_ids` (IDs der Zahler) erzeugen.
- Bereich „Bisherige Exporte“ mit Storno-Schaltfläche und Bereich „Eingezogene Beiträge (Jahr)“ mit
  „Zurücknehmen“ pro Eintrag.