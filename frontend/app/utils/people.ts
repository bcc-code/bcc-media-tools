// "kari.nordmann@bcc.media" → "Kari Nordmann". Logins carry only an email,
// so names shown for other people (presence, "updated by") come from it.
export function displayName(email: string): string {
    return email
        .split("@")[0]!
        .split(/[._-]+/)
        .filter(Boolean)
        .map((p) => p.charAt(0).toUpperCase() + p.slice(1))
        .join(" ");
}

// ["kari.nordmann@bcc.media", "ola@bcc.media"] → "Kari Nordmann and Ola".
export function listNames(emails: string[], locale: string): string {
    return new Intl.ListFormat(locale, { type: "conjunction" }).format(
        emails.map(displayName),
    );
}
