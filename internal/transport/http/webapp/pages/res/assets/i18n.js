const STRINGS = {
  en: {
    page_title: "Creator Settings",
    loading: "Loading…",
    retry: "Retry",
    back: "Back",
    close: "Close",
    saved: "Saved",
    on: "On",
    off: "Off",
    btn_refresh: "Refresh",
    toast_refreshed: "Refreshed",

    degraded_banner: "Some live Twitch status details are temporarily unavailable. Settings below still work.",
    not_registered_title: "No creator account linked yet.",
    not_registered_body: "Set up your creator account in the bot chat to manage your groups here.",
    btn_open_creator_setup: "Open Creator Setup",
    session_expired: "Your session expired. Close and reopen this from Telegram.",
    load_settings_failed: "Couldn't load your settings.",
    load_group_failed: "Couldn't load this group.",
    group_not_found: "Group not found.",

    section_account: "Twitch account",
    label_twitch: "Channel",
    label_status: "Status",
    label_subscribers: "Subscribers",
    label_banned_users: "Synced bans",
    label_last_sync: "Last sync",
    subscribers_syncing: "Syncing…",
    status_healthy: "Healthy",
    status_reconnect: "Needs reconnect",
    btn_reconnect: "Reconnect Twitch",

    section_groups: "Groups",
    no_groups: "No groups linked yet. Open the bot chat and tap Link a group in /creator.",
    onboarding_title: "Next steps",
    onboarding_step_1: "1. Link a Telegram group where you are an admin",
    onboarding_step_2: "2. Choose how unverified members are handled",
    btn_link_group: "Link a group",
    btn_link_another_group: "+ Link another group",
    members_meta: "{tracked} verified · {untracked} unverified",
    members_tracked_only: "{tracked} verified",
    group_attention_aria: "Group needs attention",

    section_share: "Share with subscribers",
    share_caption: "Paste this link in your Twitch panels or chat commands so subscribers can verify and join.",
    btn_copy_link: "Copy",
    toast_copied: "Link copied",
    err_copy_failed: "Couldn't copy link.",

    section_grace: "After a subscription ends",
    grace_caption: "Keep viewers in your groups for a grace window after their Twitch sub ends. They cannot generate new invite links during grace.",
    grace_off: "No grace period",
    grace_24h: "24 hours",
    grace_48h: "48 hours",
    grace_72h: "72 hours",
    grace_inherit: "Use creator default ({default})",

    section_blocklist: "Twitch ban sync",
    blocklist_label: "Remove Twitch-banned users",
    blocklist_caption: "Automatically kick and block users who are banned on your Twitch channel.",
    confirm_blocklist_scopes: "Blocklist sync needs extra Twitch permissions. Reconnect Twitch now?",

    section_health: "Group checks",
    health_checking: "Checking group permissions…",
    health_ok: "All group checks passed",
    health_failed: "Couldn't check group permissions.",
    health_fix_hint: "In Telegram: Group Info → Edit → Administrators → ImSub",
    btn_recheck: "Re-check",
    health_not_admin: "ImSub is not an admin in this group.",
    health_no_invite: "Bot is missing the Invite Users permission.",
    health_no_restrict: "Bot is missing the Ban/Restrict Users permission.",
    health_public: "This group is public — anyone can join via its username.",
    health_no_join_request: "Approve New Members (join by request) is disabled.",

    section_policy: "Unverified-member policy",
    policy_caption: "Controls what happens to group members who haven't linked an active Twitch subscription.",
    policy_observe: "Allow",
    policy_observe_desc: "Record unverified members without removing them",
    policy_grace_7d: "Remove after 7 days",
    policy_grace_7d_desc: "Give unverified members 7 days to verify before removal",
    policy_kick: "Remove now",
    policy_kick_desc: "Remove unverified members immediately",
    pill_observe: "Allow",
    pill_grace_7d: "7d grace",
    pill_kick: "Remove now",
    confirm_policy_kick: "Switch policy to 'Remove now'? Unverified members will be removed immediately.",
    confirm_policy_kick_count: "Switch policy to 'Remove now'? {count} unverified member(s) will be removed immediately.",
    confirm_policy_grace: "Switch policy to 'Remove after 7 days'? Unverified members will be removed after 7 days.",
    confirm_policy_grace_count: "Switch policy to 'Remove after 7 days'? {count} unverified member(s) will be removed after 7 days unless they verify.",

    section_language: "Group language",
    language_caption: "Language used for notices inside this group.",

    section_member_tags: "Member tags",
    member_tags_label: "Sync Twitch username tags",
    member_tags_caption: "Writes each verified member's Twitch name as their Telegram member tag.",
    member_tags_missing_perm: "Grant the bot the \"Manage Tags\" admin permission in this group first.",

    section_join_alerts: "Admin join alerts",
    join_alerts_label: "Notify admins on unverified joins",
    join_alerts_caption: "Send private in-group alerts to human admins whenever someone joins without a verified subscription.",

    section_group_grace: "Subscription-end grace override",
    group_grace_caption: "Override your default grace period for this group only.",

    section_danger: "Danger zone",
    btn_unlink_keep: "Unlink group (keep members)",
    btn_unlink_kick: "Unlink group and kick members",
    confirm_unlink_keep: "Unlink this group? Members will keep their current access until removed manually.",
    confirm_unlink_kick: "Unlink this group and remove all verified members? This cannot be undone.",
    confirm_unlink_kick_count: "Unlink this group and remove {count} verified member(s)? This cannot be undone.",
    toast_unlinked: "Group unlinked",

    time_just_now: "Just now",
    time_mins_ago: "{n}m ago",
    time_hours_ago: "{n}h ago",
    time_days_ago: "{n}d ago",

    err_invalid_init_data: "Your session expired. Close and reopen this from Telegram.",
    err_not_managed: "This group is no longer linked to your creator account.",
    err_not_owner: "You don't own this group.",
    err_not_registered: "No creator account linked yet.",
    err_missing_scopes: "Reconnect Twitch to grant the permissions needed for ban sync.",
    err_missing_bot_permission: "Grant the bot the 'Manage Tags' admin permission in this group first.",
    err_rate_limited: "Too many requests. Wait a moment and try again.",
    err_reconnect: "Couldn't start Twitch reconnect.",
    err_update_grace: "Couldn't update grace period.",
    err_update_blocklist: "Couldn't update ban sync.",
    err_update_policy: "Couldn't update group policy.",
    err_update_language: "Couldn't update group language.",
    err_update_tags: "Couldn't update member tags.",
    err_update_join_alerts: "Couldn't update admin join alerts.",
    err_unlink: "Couldn't unlink group.",
  },
  it: {
    page_title: "Impostazioni Creator",
    loading: "Caricamento…",
    retry: "Riprova",
    back: "Indietro",
    close: "Chiudi",
    saved: "Salvato",
    on: "Attivo",
    off: "Spento",
    btn_refresh: "Aggiorna",
    toast_refreshed: "Aggiornato",

    degraded_banner: "Alcuni dati live di Twitch non sono disponibili al momento. Le impostazioni qui sotto funzionano comunque.",
    not_registered_title: "Nessun account creator collegato.",
    not_registered_body: "Configura il tuo account creator nella chat del bot per gestire i tuoi gruppi qui.",
    btn_open_creator_setup: "Apri setup creator",
    session_expired: "Sessione scaduta. Chiudi e riapri l'app da Telegram.",
    load_settings_failed: "Impossibile caricare le impostazioni.",
    load_group_failed: "Impossibile caricare questo gruppo.",
    group_not_found: "Gruppo non trovato.",

    section_account: "Account Twitch",
    label_twitch: "Canale",
    label_status: "Stato",
    label_subscribers: "Abbonati",
    label_banned_users: "Ban sincronizzati",
    label_last_sync: "Ultimo sync",
    subscribers_syncing: "Sincronizzazione…",
    status_healthy: "Attivo",
    status_reconnect: "Da ricollegare",
    btn_reconnect: "Ricollega Twitch",

    section_groups: "Gruppi",
    no_groups: "Nessun gruppo collegato. Apri la chat del bot e tocca Collega un gruppo in /creator.",
    onboarding_title: "Prossimi passi",
    onboarding_step_1: "1. Collega un gruppo Telegram di cui sei amministratore",
    onboarding_step_2: "2. Scegli come gestire i membri non verificati",
    btn_link_group: "Collega un gruppo",
    btn_link_another_group: "+ Collega un altro gruppo",
    members_meta: "{tracked} verificati · {untracked} non verificati",
    members_tracked_only: "{tracked} verificati",
    group_attention_aria: "Il gruppo richiede attenzione",

    section_share: "Condividi con gli abbonati",
    share_caption: "Incolla questo link nei pannelli Twitch o nei comandi chat così gli abbonati possono verificarsi ed entrare.",
    btn_copy_link: "Copia",
    toast_copied: "Link copiato",
    err_copy_failed: "Impossibile copiare il link.",

    section_grace: "A fine abbonamento",
    grace_caption: "Mantieni i viewer nei tuoi gruppi per un periodo di grazia dopo la fine dell'abbonamento Twitch. Durante la grazia non possono creare nuovi inviti.",
    grace_off: "Nessun periodo di grazia",
    grace_24h: "24 ore",
    grace_48h: "48 ore",
    grace_72h: "72 ore",
    grace_inherit: "Predefinito creator ({default})",

    section_blocklist: "Sync ban di Twitch",
    blocklist_label: "Rimuovi utenti bannati su Twitch",
    blocklist_caption: "Rimuove e blocca automaticamente gli utenti bannati sul tuo canale Twitch.",
    confirm_blocklist_scopes: "Il sync dei ban richiede permessi Twitch aggiuntivi. Vuoi ricollegare Twitch ora?",

    section_health: "Controlli gruppo",
    health_checking: "Verifica permessi gruppo…",
    health_ok: "Tutti i controlli superati",
    health_failed: "Impossibile verificare i permessi del gruppo.",
    health_fix_hint: "Su Telegram: Info gruppo → Modifica → Amministratori → ImSub",
    btn_recheck: "Ricontrolla",
    health_not_admin: "ImSub non è amministratore in questo gruppo.",
    health_no_invite: "Al bot manca il permesso Invita utenti.",
    health_no_restrict: "Al bot manca il permesso Banna/limita utenti.",
    health_public: "Questo gruppo è pubblico: chiunque può unirsi tramite username.",
    health_no_join_request: "L'approvazione dei nuovi membri (richiesta di ingresso) è disattivata.",

    section_policy: "Membri non verificati",
    policy_caption: "Decide cosa succede ai membri del gruppo senza un abbonamento Twitch attivo collegato.",
    policy_observe: "Consenti",
    policy_observe_desc: "Registra i membri non verificati senza rimuoverli",
    policy_grace_7d: "Rimuovi dopo 7 giorni",
    policy_grace_7d_desc: "Concede 7 giorni per verificarsi prima della rimozione",
    policy_kick: "Rimuovi subito",
    policy_kick_desc: "Rimuove immediatamente i membri non verificati",
    pill_observe: "Consenti",
    pill_grace_7d: "Grazia 7g",
    pill_kick: "Rimuovi subito",
    confirm_policy_kick: "Passare a 'Rimuovi subito'? I membri non verificati verranno rimossi immediatamente.",
    confirm_policy_kick_count: "Passare a 'Rimuovi subito'? Rimozione immediata dei membri non verificati (interessati: {count}).",
    confirm_policy_grace: "Passare a 'Rimuovi dopo 7 giorni'? I membri non verificati verranno rimossi dopo 7 giorni.",
    confirm_policy_grace_count: "Passare a 'Rimuovi dopo 7 giorni'? I membri non verificati verranno rimossi dopo 7 giorni se non si verificano (interessati: {count}).",

    section_language: "Lingua del gruppo",
    language_caption: "Lingua usata per gli avvisi in questo gruppo.",

    section_member_tags: "Tag membri",
    member_tags_label: "Sincronizza tag username Twitch",
    member_tags_caption: "Scrive il nome Twitch di ogni membro verificato nel suo tag membro su Telegram.",
    member_tags_missing_perm: "Concedi prima al bot il permesso admin \"Gestisci tag\" in questo gruppo.",

    section_join_alerts: "Avvisi admin all'ingresso",
    join_alerts_label: "Avvisa gli admin per ingressi non verificati",
    join_alerts_caption: "Invia avvisi privati nel gruppo agli admin umani quando qualcuno entra senza un abbonamento verificato.",

    section_group_grace: "Periodo di grazia del gruppo",
    group_grace_caption: "Sovrascrive il periodo di grazia predefinito solo per questo gruppo.",

    section_danger: "Zona pericolosa",
    btn_unlink_keep: "Scollega gruppo (mantieni membri)",
    btn_unlink_kick: "Scollega gruppo e rimuovi membri",
    confirm_unlink_keep: "Scollegare questo gruppo? I membri manterranno l'accesso finché non saranno rimossi manualmente.",
    confirm_unlink_kick: "Scollegare questo gruppo e rimuovere tutti i membri verificati? Questa azione è irreversibile.",
    confirm_unlink_kick_count: "Scollegare questo gruppo e rimuovere i membri verificati (interessati: {count})? Questa azione è irreversibile.",
    toast_unlinked: "Gruppo scollegato",

    time_just_now: "Adesso",
    time_mins_ago: "{n} min fa",
    time_hours_ago: "{n} h fa",
    time_days_ago: "{n} g fa",

    err_invalid_init_data: "Sessione scaduta. Chiudi e riapri l'app da Telegram.",
    err_not_managed: "Questo gruppo non è più collegato al tuo account creator.",
    err_not_owner: "Non sei il proprietario di questo gruppo.",
    err_not_registered: "Nessun account creator collegato.",
    err_missing_scopes: "Ricollega Twitch per concedere i permessi necessari al sync dei ban.",
    err_missing_bot_permission: "Concedi prima al bot il permesso admin 'Gestisci tag' in questo gruppo.",
    err_rate_limited: "Troppe richieste. Attendi un attimo e riprova.",
    err_reconnect: "Impossibile avviare il ricollegamento Twitch.",
    err_update_grace: "Impossibile aggiornare il periodo di grazia.",
    err_update_blocklist: "Impossibile aggiornare il sync dei ban.",
    err_update_policy: "Impossibile aggiornare la policy del gruppo.",
    err_update_language: "Impossibile aggiornare la lingua del gruppo.",
    err_update_tags: "Impossibile aggiornare i tag membri.",
    err_update_join_alerts: "Impossibile aggiornare gli avvisi admin.",
    err_unlink: "Impossibile scollegare il gruppo.",
  },
};

function normalizeLang(raw) {
  if (typeof raw !== "string") return "";
  const lower = raw.trim().toLowerCase();
  if (lower === "it" || lower.startsWith("it-") || lower.startsWith("it_")) {
    return "it";
  }
  if (lower !== "") {
    return "en";
  }
  return "";
}

let currentLang = "en";

export function initLanguage(serverLang) {
  const tg = window.Telegram && window.Telegram.WebApp;
  const tgLang = tg && tg.initDataUnsafe && tg.initDataUnsafe.user && tg.initDataUnsafe.user.language_code;
  currentLang = normalizeLang(tgLang) || normalizeLang(serverLang) || normalizeLang(navigator.language) || "en";
  document.documentElement.lang = currentLang;
  document.title = t("page_title");
  const skel = document.querySelector(".skeleton-wrap");
  if (skel) skel.setAttribute("aria-label", t("loading"));
  return currentLang;
}

export function getLang() {
  return currentLang;
}

export function t(key, vars) {
  const table = STRINGS[currentLang] || STRINGS.en;
  let text = table[key] ?? STRINGS.en[key] ?? key;
  if (vars) {
    for (const [name, value] of Object.entries(vars)) {
      text = text.replaceAll(`{${name}}`, String(value));
    }
  }
  return text;
}

export function formatRelativeTime(iso) {
  if (!iso) return "";
  const ms = Date.parse(iso);
  if (Number.isNaN(ms)) return "";
  const diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (diffSec < 60) return t("time_just_now");
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return t("time_mins_ago", { n: diffMin });
  const diffHours = Math.floor(diffMin / 60);
  if (diffHours < 24) return t("time_hours_ago", { n: diffHours });
  return t("time_days_ago", { n: Math.floor(diffHours / 24) });
}
