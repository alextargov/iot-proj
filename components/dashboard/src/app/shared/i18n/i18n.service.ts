import { DOCUMENT, registerLocaleData } from '@angular/common';
import localeDe from '@angular/common/locales/de';
import { Inject, Injectable } from '@angular/core';
import { BehaviorSubject } from 'rxjs';
import { LEGACY_GERMAN } from './legacy-translations';

registerLocaleData(localeDe);
export type AppLocale = 'en' | 'de';

/** English source strings are the fallback. Only explicitly owned UI text is translated. */
export const GERMAN = {
    ...LEGACY_GERMAN,
    'IoT Platform': 'IoT-Plattform',
    'Connect. Observe. Automate.': 'Verbinden. Beobachten. Automatisieren.',
    Monitor: 'Überwachen', Connect: 'Verbinden', Automate: 'Automatisieren', Manage: 'Verwalten',
    'Operations overview': 'Betriebsübersicht',
    'Your connected workspace': 'Ihr vernetzter Arbeitsbereich',
    'Monitor your fleet, resolve issues, and keep automations moving.': 'Überwachen Sie Ihre Geräteflotte, beheben Sie Probleme und verwalten Sie Ihre Automatisierungen.',
    'Refreshing…': 'Wird aktualisiert…',
    'Refresh failed': 'Aktualisierung fehlgeschlagen',
    'Auto-refresh every 30 seconds': 'Automatische Aktualisierung alle 30 Sekunden',
    'Showing the last available overview. Refresh to try again.': 'Die zuletzt verfügbare Übersicht wird angezeigt. Aktualisieren Sie, um es erneut zu versuchen.',
    'Workspace statistics': 'Statistik des Arbeitsbereichs',
    'Total devices': 'Geräte insgesamt',
    'Explore your device fleet': 'Geräteflotte erkunden',
    'Active devices': 'Aktive Geräte',
    'Online and operational': 'Online und betriebsbereit',
    'Automation widgets': 'Automatisierungs-Widgets',
    'Build and manage workflows': 'Abläufe erstellen und verwalten',
    'Alert data unavailable': 'Alarmdaten nicht verfügbar',
    'Count from 100 recent events': 'Anzahl aus 100 aktuellen Ereignissen',
    'Start with your first device': 'Starten Sie mit Ihrem ersten Gerät',
    'Connect a device, explore its metrics, then build your first automation.': 'Verbinden Sie ein Gerät, erkunden Sie seine Messwerte und erstellen Sie Ihre erste Automatisierung.',
    'Your workspace is ready. Ask an operator to connect the first device.': 'Ihr Arbeitsbereich ist bereit. Bitten Sie einen Operator, das erste Gerät zu verbinden.',
    'Connect a device': 'Gerät verbinden',
    'Fleet health': 'Flottenzustand',
    'Current device status across this workspace': 'Aktueller Gerätestatus in diesem Arbeitsbereich',
    'of devices active': 'der Geräte aktiv',
    'Awaiting setup': 'Einrichtung ausstehend',
    'Needs attention': 'Handlungsbedarf',
    'Errors and unreachable devices': 'Fehler und nicht erreichbare Geräte',
    'No device issues reported': 'Keine Geräteprobleme gemeldet',
    'No devices to monitor yet': 'Noch keine Geräte zur Überwachung',
    'Device errors and connectivity issues will appear here.': 'Gerätefehler und Verbindungsprobleme werden hier angezeigt.',
    'IoT device': 'IoT-Gerät',
    'Connected devices will appear here.': 'Verbundene Geräte werden hier angezeigt.',
    'Automation workspace': 'Automatisierungsbereich',
    'Recently updated widgets': 'Kürzlich aktualisierte Widgets',
    'Scheduled automation': 'Geplante Automatisierung',
    'Put your devices to work': 'Lassen Sie Ihre Geräte arbeiten',
    'Use visual blocks or code to automate your devices.': 'Automatisieren Sie Ihre Geräte mit visuellen Blöcken oder Code.',
    'Create automation': 'Automatisierung erstellen',
    'Build your connected workspace': 'Gestalten Sie Ihren vernetzten Arbeitsbereich',
    'Tools for the next step': 'Werkzeuge für den nächsten Schritt',
    'Discover devices': 'Geräte entdecken',
    'Review local-network candidates': 'Kandidaten im lokalen Netzwerk prüfen',
    'Organize your fleet': 'Flotte organisieren',
    'Manage device groups': 'Gerätegruppen verwalten',
    'Explore simulators': 'Simulatoren erkunden',
    'Test with simulated telemetry': 'Mit simulierten Messwerten testen',
    'Skip to main content': 'Zum Hauptinhalt springen',
    'Main navigation': 'Hauptnavigation',
    'Main content': 'Hauptinhalt',
    'Open navigation menu': 'Navigation öffnen',
    'Close navigation menu': 'Navigation schließen',
    Guest: 'Gast', Login: 'Anmelden', Logout: 'Abmelden', Home: 'Startseite',
    Dashboards: 'Dashboards', Widgets: 'Widgets', Devices: 'Geräte', Alerts: 'Alarme',
    Rules: 'Regeln', Integrations: 'Integrationen', 'Data model': 'Datenmodell', Admin: 'Verwaltung',
    Administration: 'Verwaltung', Language: 'Sprache', Workspace: 'Arbeitsbereich',
    'Personal workspace': 'Persönlicher Arbeitsbereich',
    'Switch to light mode': 'Hellen Modus aktivieren', 'Switch to dark mode': 'Dunklen Modus aktivieren',
    'No dashboards yet': 'Noch keine Dashboards', 'New Dashboard': 'Neues Dashboard',
    Rename: 'Umbenennen', 'Set as Default': 'Als Standard festlegen', 'Dashboard actions': 'Dashboard-Aktionen',
    'Loading…': 'Wird geladen…', Loading: 'Wird geladen', 'Please wait…': 'Bitte warten…',
    'Something went wrong': 'Ein Fehler ist aufgetreten', 'Try again': 'Erneut versuchen', Retry: 'Erneut versuchen',
    Refresh: 'Aktualisieren', 'Load more': 'Weitere laden', 'Next page': 'Nächste Seite',
    'Previous page': 'Vorherige Seite', 'First page': 'Erste Seite', 'Last page': 'Letzte Seite',
    'Items per page': 'Einträge pro Seite', of: 'von', Back: 'Zurück', Cancel: 'Abbrechen',
    Save: 'Speichern', Delete: 'Löschen', Edit: 'Bearbeiten', Create: 'Erstellen', Close: 'Schließen',
    Name: 'Name', Description: 'Beschreibung', Status: 'Status', Actions: 'Aktionen',
    'No results': 'Keine Ergebnisse', 'No entries yet': 'Noch keine Einträge',
    'Failed to load data. Please try again.': 'Daten konnten nicht geladen werden. Bitte erneut versuchen.',
    'Could not save changes. Please try again.': 'Änderungen konnten nicht gespeichert werden. Bitte erneut versuchen.',
    'Changes saved': 'Änderungen gespeichert', 'Select a device': 'Gerät auswählen',
    'Type the name to confirm:': 'Geben Sie zur Bestätigung den Namen ein:', 'Confirmation text': 'Bestätigungstext',
    'Groups could not be loaded. Group-filtered results are hidden.': 'Gruppen konnten nicht geladen werden. Nach Gruppen gefilterte Ergebnisse werden ausgeblendet.',
    'Execution history': 'Ausführungsverlauf', 'Execution logs': 'Ausführungsprotokolle',
    'Deployment readiness is not JavaScript completion.': 'Bereitstellung bedeutet nicht, dass das JavaScript-Programm abgeschlossen ist.',
    'Select an execution to view its logs.': 'Wählen Sie eine Ausführung, um ihre Protokolle anzuzeigen.',
    'Execution logs require the workspace OPERATOR role.': 'Ausführungsprotokolle erfordern die Rolle OPERATOR im Arbeitsbereich.',
    'No executions yet': 'Noch keine Ausführungen', Trigger: 'Auslöser', Created: 'Erstellt', Updated: 'Aktualisiert',
    Finished: 'Abgeschlossen', Message: 'Meldung', 'View logs': 'Protokolle anzeigen',
    'Log tail lines': 'Letzte Protokollzeilen', 'No log output available': 'Keine Protokollausgabe verfügbar',
    'Logs could not be loaded.': 'Protokolle konnten nicht geladen werden.',
    QUEUED: 'In Warteschlange', BUILDING: 'Wird gebaut', DEPLOYING: 'Wird bereitgestellt', READY: 'Bereit',
    FAILED: 'Fehlgeschlagen', SUPERSEDED: 'Ersetzt', MANUAL: 'Manuell', SCHEDULED: 'Geplant', UPDATE: 'Aktualisierung',
    'Audit log': 'Audit-Protokoll', 'Apply filters': 'Filter anwenden', 'Clear filters': 'Filter zurücksetzen',
    'Actor ID': 'Akteur-ID', Action: 'Aktion', 'Resource type': 'Ressourcentyp', 'Resource ID': 'Ressourcen-ID',
    'Audit details': 'Audit-Details', Timestamp: 'Zeitpunkt', 'No audit events match these filters.': 'Keine Audit-Ereignisse entsprechen diesen Filtern.',
    'Filters apply to the current page of 50 events.': 'Filter gelten für die aktuelle Seite mit 50 Ereignissen.',
    Users: 'Benutzer', Organizations: 'Organisationen', Role: 'Rolle', Username: 'Benutzername',
    'Global role': 'Globale Rolle', 'Workspace role': 'Arbeitsbereich-Rolle',
    'User roles are global. Workspace memberships are managed separately.': 'Benutzerrollen sind global. Mitgliedschaften in Arbeitsbereichen werden separat verwaltet.',
    'Search users': 'Benutzer suchen', 'Username or ID': 'Benutzername oder ID',
    'New organization name': 'Name der neuen Organisation', Member: 'Mitglied',
    'User ID': 'Benutzer-ID', 'Add member': 'Mitglied hinzufügen', 'Remove member': 'Mitglied entfernen',
    'Delete organization': 'Organisation löschen',
    'Device groups': 'Gerätegruppen', 'Create group': 'Gruppe erstellen', 'Edit group': 'Gruppe bearbeiten',
    'Filter groups': 'Gruppen filtern', 'View devices': 'Geräte anzeigen', 'Select up to 100 devices.': 'Wählen Sie bis zu 100 Geräte.',
    'Devices are kept. Child groups become root groups.': 'Geräte bleiben erhalten. Untergruppen werden zu Hauptgruppen.',
    'Parent group': 'Übergeordnete Gruppe', 'No parent': 'Keine übergeordnete Gruppe',
    'All groups': 'Alle Gruppen', Group: 'Gruppe', 'Assign device': 'Gerät zuweisen',
    'Remove device': 'Gerät entfernen', 'No devices in this group': 'Keine Geräte in dieser Gruppe',
    'Delete group?': 'Gruppe löschen?', 'Child groups must be removed or moved first.': 'Untergruppen müssen zuerst entfernt oder verschoben werden.',
    'Select a group to manage its devices.': 'Wählen Sie eine Gruppe, um ihre Geräte zu verwalten.',
    'Device simulators': 'Gerätesimulatoren', 'Configure simulator': 'Simulator konfigurieren',
    'Edit simulator': 'Simulator bearbeiten', 'Delete simulator?': 'Simulator löschen?',
    'Simulators emit metrics for existing devices; they do not create hardware.': 'Simulatoren senden Messwerte für bestehende Geräte; sie erstellen keine Hardware.',
    'Metric name': 'Messwertname', Unit: 'Einheit', Pattern: 'Muster', Minimum: 'Minimum', Maximum: 'Maximum',
    'Interval (seconds)': 'Intervall (Sekunden)', 'Period (seconds)': 'Periode (Sekunden)',
    'Simulate operations': 'Befehle simulieren', 'Samples emitted': 'Gesendete Messwerte', 'Last run': 'Letzte Ausführung',
    'Last error': 'Letzter Fehler', Start: 'Starten', Pause: 'Pausieren', Stop: 'Stoppen',
    RUNNING: 'Läuft', PAUSED: 'Pausiert', STOPPED: 'Gestoppt',
    CONSTANT: 'Konstant', RANDOM: 'Zufällig', SINE: 'Sinus', STEP: 'Stufen',
    'Minimum must not exceed maximum.': 'Das Minimum darf das Maximum nicht überschreiten.',
    'Discovery candidates': 'Entdeckte Gerätekandidaten', 'Add manually': 'Manuell hinzufügen',
    'Report candidate': 'Kandidaten melden', 'Remove candidate': 'Kandidaten entfernen',
    'No candidates found': 'Keine Kandidaten gefunden', Address: 'Adresse', Protocol: 'Protokoll',
    'Service type': 'Diensttyp', Location: 'Standort-URL', Server: 'Server', Fingerprint: 'Fingerabdruck',
    'Last seen': 'Zuletzt gesehen', Expires: 'Läuft ab', 'TTL (seconds)': 'Gültigkeit (Sekunden)',
    'Collector instructions': 'Anleitung für den Collector',
    'From components/orchestrator, replace the interface, workspace UUID and token-file path for your environment:': 'Führen Sie den Befehl in components/orchestrator aus. Ersetzen Sie Netzwerkschnittstelle, Arbeitsbereich-UUID und Token-Dateipfad entsprechend Ihrer Umgebung:',
    'Discovery metadata is untrusted. Review URLs and choose a data model before creating a device.': 'Entdeckungsdaten sind nicht vertrauenswürdig. Prüfen Sie URLs und wählen Sie ein Datenmodell, bevor Sie ein Gerät erstellen.',
    'Run the SSDP collector on the device network, not in the browser or Kubernetes pod. Report candidates through the authenticated GraphQL reportDiscoveredDevices mutation using X-Workspace-ID. No URL is fetched and no device is created automatically.': 'Führen Sie den SSDP-Collector im Gerätenetzwerk aus, nicht im Browser oder Kubernetes-Pod. Melden Sie Kandidaten über die authentifizierte GraphQL-Mutation reportDiscoveredDevices mit X-Workspace-ID. Es werden keine URLs abgerufen und keine Geräte automatisch erstellt.',
    'Review discovered device': 'Entdecktes Gerät überprüfen',
    'Legacy pages may still contain English text.': 'Benutzerinhalte, Servermeldungen und externe Editoren werden nicht übersetzt.',
    'Create device': 'Gerät erstellen', 'Device name': 'Gerätename', 'Device URL': 'Geräte-URL',
    'Device create': 'Gerät erstellen', Metadata: 'Metadaten', Connectivity: 'Verbindung',
    'Name is required.': 'Name ist erforderlich.', 'A data model is required.': 'Ein Datenmodell ist erforderlich.',
    'Authorization data to access the device APIs': 'Zugangsdaten für die Geräte-APIs',
    'Device summary': 'Geräteübersicht', 'Basic information': 'Grundinformationen', Connection: 'Verbindung',
    Authorization: 'Autorisierung', 'Authorization policy': 'Autorisierungsrichtlinie', 'Selected model': 'Ausgewähltes Modell',
    'Saving…': 'Wird gespeichert…', 'Save device': 'Gerät speichern', 'Enter device name': 'Gerätenamen eingeben',
    'Name is required': 'Name ist erforderlich', 'Name cannot exceed 128 characters': 'Der Name darf höchstens 128 Zeichen enthalten',
    'Enter device description': 'Gerätebeschreibung eingeben', 'Description is required': 'Beschreibung ist erforderlich',
    'Description cannot exceed 512 characters': 'Die Beschreibung darf höchstens 512 Zeichen enthalten',
    'Test connection': 'Verbindung testen', 'Turn on endpoint': 'Endpunkt zum Einschalten', 'Turn off endpoint': 'Endpunkt zum Ausschalten',
    'Remove tag': 'Tag entfernen', 'Add tag…': 'Tag hinzufügen…', 'Select or search data model': 'Datenmodell auswählen oder suchen',
    'Schema preview': 'Schemavorschau', Code: 'Code',
    'Communication direction': 'Kommunikationsrichtung',
    'Server → Device (send commands to device)': 'Server → Gerät (Befehle an das Gerät senden)',
    'Device → Server (device sends metrics)': 'Gerät → Server (Gerät sendet Messwerte)',
    'Device authentication': 'Geräteauthentifizierung', 'Configure how the server authenticates with the device': 'Konfigurieren Sie die Authentifizierung des Servers beim Gerät',
    Password: 'Passwort', 'Client secret': 'Client-Geheimnis', 'Hide password': 'Passwort verbergen', 'Show password': 'Passwort anzeigen',
    'Hide client secret': 'Client-Geheimnis verbergen', 'Show client secret': 'Client-Geheimnis anzeigen',
    'Token endpoint used to fetch an access token': 'Token-Endpunkt zum Abrufen eines Zugangstokens',
    'Certificate URL': 'Zertifikat-URL', 'Certificate (PEM)': 'Zertifikat (PEM)',
    'Token endpoint the certificate authenticates against': 'Token-Endpunkt für die Zertifikatsauthentifizierung',
    'Hide token': 'Token verbergen', 'Show token': 'Token anzeigen', 'Device communication token': 'Geräte-Kommunikationstoken',
    'Token will be generated after device creation': 'Das Token wird nach dem Erstellen des Geräts generiert',
    'Generated token': 'Generiertes Token', 'Token will appear here after device creation': 'Das Token erscheint hier nach dem Erstellen des Geräts',
    'Copy token': 'Token kopieren', 'Copy token to clipboard': 'Token in die Zwischenablage kopieren',
    'Please select a data model': 'Bitte wählen Sie ein Datenmodell', 'Successfully created device': 'Gerät erfolgreich erstellt',
    'Device token generated': 'Gerätetoken generiert', 'Failed to generate device token': 'Gerätetoken konnte nicht generiert werden',
    'Failed to create device': 'Gerät konnte nicht erstellt werden', 'Device is reachable': 'Gerät ist erreichbar',
    'Device is not reachable': 'Gerät ist nicht erreichbar', 'Failed to test connection': 'Verbindung konnte nicht getestet werden',
    'Widget run triggered': 'Widget-Ausführung gestartet', 'Failed to trigger widget run': 'Widget-Ausführung konnte nicht gestartet werden',
    'This action cannot be undone.': 'Diese Aktion kann nicht rückgängig gemacht werden.',
    Live: 'Live', 'Connecting…': 'Verbindung wird hergestellt…', Offline: 'Offline',
    'Realtime updates are active': 'Echtzeit-Aktualisierungen sind aktiv', 'Connecting to realtime updates…': 'Verbindung für Echtzeit-Aktualisierungen wird hergestellt…',
    'Realtime updates are unavailable — data may be stale': 'Echtzeit-Aktualisierungen nicht verfügbar — Daten sind möglicherweise veraltet',
    'Welcome back': 'Willkommen zurück', 'Please login to your account': 'Bitte melden Sie sich bei Ihrem Konto an',
    'No users match your search.': 'Keine Benutzer entsprechen Ihrer Suche.', 'Select page of users': 'Benutzerseite auswählen',
    'No organizations yet. Create one above to start managing members.': 'Noch keine Organisationen. Erstellen Sie eine Organisation, um Mitglieder zu verwalten.',
    'Not scheduled': 'Nicht geplant', 'Next run': 'Nächste Ausführung', 'Last executed': 'Zuletzt ausgeführt', 'Paused (widget inactive)': 'Pausiert (Widget inaktiv)',
    'No linked devices': 'Keine verknüpften Geräte', 'This widget is not linked to any devices.': 'Dieses Widget ist mit keinem Gerät verknüpft.',
    'No code generated': 'Kein Code generiert', 'This widget has no generated code yet.': 'Für dieses Widget wurde noch kein Code generiert.',
    'Loading widget…': 'Widget wird geladen…', 'Widget not found': 'Widget nicht gefunden',
    'This widget could not be loaded. It may have been deleted.': 'Das Widget konnte nicht geladen werden. Es wurde möglicherweise gelöscht.', 'Back to widgets': 'Zurück zu Widgets',
    'Enter your username': 'Benutzernamen eingeben', 'Enter your password': 'Passwort eingeben',
    'Username is required': 'Benutzername ist erforderlich', 'Password is required': 'Passwort ist erforderlich',
    'Your session has expired. Please log in again.': 'Ihre Sitzung ist abgelaufen. Bitte melden Sie sich erneut an.',
    'Cannot reach the server. Check your connection and try again.': 'Der Server ist nicht erreichbar. Prüfen Sie die Verbindung und versuchen Sie es erneut.',
    'Device metadata': 'Gerätedaten', Authentication: 'Authentifizierung', Review: 'Überprüfen',
    Next: 'Weiter', Reset: 'Zurücksetzen', Tags: 'Tags', Overview: 'Übersicht', Schedule: 'Zeitplan',
    'Run now': 'Jetzt ausführen', 'Linked devices': 'Verknüpfte Geräte', 'Generated code': 'Generierter Code',
} satisfies Record<string, string>;

export type TranslationKey = keyof typeof GERMAN;
export type TranslationParams = Readonly<Record<string, string | number>>;

@Injectable({ providedIn: 'root' })
export class I18nService {
    private readonly key = 'iot.locale';
    public readonly locale$ = new BehaviorSubject<AppLocale>('en');
    public get locale(): AppLocale { return this.locale$.value; }

    constructor(@Inject(DOCUMENT) private document: Document) {
        let stored: string | null = null;
        try { stored = localStorage.getItem(this.key); } catch { /* Storage may be unavailable. */ }
        this.setLocale(stored === 'de' ? 'de' : 'en');
    }

    public setLocale(locale: AppLocale): void {
        if (locale !== 'en' && locale !== 'de') return;
        this.document.documentElement.lang = locale;
        this.locale$.next(locale);
        try { localStorage.setItem(this.key, locale); } catch { /* Still translate in memory. */ }
    }

    public translate(source: string, params?: TranslationParams): string {
        const translated = this.locale === 'de' && Object.prototype.hasOwnProperty.call(GERMAN, source)
            ? (GERMAN as Record<string, string>)[source] : source;
        // Substitute only catalog placeholders, never translate or re-parse parameter values.
        return params ? translated.replace(/\{(\w+)\}/g, (match, key: string) =>
            Object.prototype.hasOwnProperty.call(params, key) ? String(params[key]) : match) : translated;
    }

    /** Checked catalog key for messages assembled in TypeScript. */
    public message(source: TranslationKey, params?: TranslationParams): string {
        return this.translate(source, params);
    }
}
