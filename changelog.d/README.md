# Changelog fragments

Add one Markdown file per user-visible change in this directory, named after the topic (for example `tray-icon.md`). Write in the past tense and group under `### Added`, `### Changed`, `### Fixed` or `### Security` as appropriate:

```markdown
### Fixed
- Remote host collection no longer fails when `remote.env` contains comments.
```

At release time fragments are folded into `CHANGELOG.md` under the new version heading and removed from this directory. Documentation-only or internal-only changes do not need a fragment.
