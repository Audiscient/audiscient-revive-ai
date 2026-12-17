# Security and data safety

This is a preview for evaluation in disposable folders. Keep an independent copy of any important data. Do not rely on this utility as your only backup.

If you suspect a security issue, use GitHub's private vulnerability reporting option if the repository has enabled it. If that option is unavailable, open a public issue asking for a private contact channel without including the sensitive details. A maintainer can then arrange a private report.

For a suspected data-loss incident, stop writes to the affected folder. Preserve all originals and working copies separately. Provide the version, platform, operation and synthetic reproduction where possible. Exclude personal paths, chat content, tokens, backups, database files and real profiles.

## Data boundaries

The app inspects local profiles and user-provided exports. A Windows-protected restore receipt is scoped to the current user and chosen folders. A process running as the same user could still change local files. Keep private copies in a location under your control. Windows account protection for the receipt does not encrypt the backup files.

For reporting, include an example generated from scratch. State whether the source changed, whether a user confirmed the operation, and whether the application was restarted. Stop reproducing an issue if it could affect real data. A public issue is never the place for private data or exploit details.

## Optional diagnostics

Review the [sharing controls](docs/guide.md#choose-what-to-share) before using an assistant. The default preview contains diagnostic counts and fixed labels. A masked sample can reveal punctuation, offsets and lengths. Decline if that information is sensitive. Sending to Codex submits a request. Opening a ChatGPT draft with an attachment can start an upload before you send the message.

Treat text from a file or model as untrusted. The application does not grant an assistant authority to approve a repair, clear a review or restore a file. Report unexpected disclosures privately. Use a fabricated marker to reproduce them.
