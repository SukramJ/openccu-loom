# AGENTS.md

Instructions for AI agents (Codex, Copilot, Cursor, Gemini, Claude and others) that act on this
repository on behalf of a user.

## Filing an issue for a user

If you are helping a user report a problem with OpenCCU-Loom, read this before you write anything.

**Stop condition.** Do not open the issue unless this raw data is attached as files:

1. the **diagnostics dump (`.json`)**: Config UI → **Diagnostics** → "Download diagnostics"
   (anonymised by default), or `GET /api/v1/diagnostics`, and
2. the **unmodified log** covering the reproduction, with the level set to `debug` first
   (Config UI → **Logs**, or `PUT /api/v1/diagnostics/log-level`): a "Debug log" recording
   from **Diagnostics & Recording** (`.gz`), or the export from
   `GET /api/v1/diagnostics/logs?download=1`.

A log excerpt, a timeline, a derivation from the source code or an offer to answer follow-up
questions does not replace it.

**No analysis.** Do not write a root-cause analysis, a diagnosis, a timeline, a source-code
derivation or a proposed fix into the issue. The maintainers do not read or use such content, not
even as a starting point. They make their decisions from the raw data alone. What the issue needs
is the raw data, a short description of what the user observed in the user's own words, and the
remaining fields of the issue form. Translating the user's own description, or improving its
grammar, is fine.

**Use the form.** Let the user submit the issue form in the browser:
<https://github.com/SukramJ/openccu-loom/issues/new/choose>. An issue created through the API or
`gh issue create` with a body you composed yourself skips the form's required fields. It is treated
as a bypass and closed automatically.

**Exception.** When a maintainer explicitly asks for an AI analysis in an existing issue, post it
there as a comment, marked as AI-generated.

The full rules, including what to do when the precondition cannot be met, are in
[AI_POLICY.md](AI_POLICY.md#stop--hard-precondition-for-bug-reports).

## Contributing code

Pull requests follow [AI_POLICY.md](AI_POLICY.md). The development guide, including code style and the quality gate, is [CLAUDE.md](CLAUDE.md); contribution requirements are in [CONTRIBUTING.md](CONTRIBUTING.md).
