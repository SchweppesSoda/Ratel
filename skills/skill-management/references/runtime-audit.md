# Runtime audit

- Use `skillshare doctor -g --json` for distribution and `skillshare audit -g --format json` for security findings. Inspect warnings, scan errors and the configured severity threshold.
- Use `ratel skills audit --repo-root <source> --json` for static metadata, relative references, per-borrower resource permissions and declared imports. Review cross-directory findings individually. Directories from independent sources can have different policies.
- From a trusted `work-skills` checkout, run `python -B scripts/check_system_python.py` with its designated system Python 3.12. This checks packages, imports, script help and `pip check`. Use `--strict-versions` for exact direct pins. Keep a version drift distinct from a missing import. Package changes require their own maintenance scope.
- Verify the selected client's interpreter using [client verification](client-verification.md). Separate a successful help probe from a successful business operation.
