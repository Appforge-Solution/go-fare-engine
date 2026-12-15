# Security policy

Please report vulnerabilities privately through [GitHub security advisories](https://github.com/Appforge-Solution/go-fare-engine/security/advisories/new).
If private reporting is unavailable, contact [AppForge Solution Kft.](https://appforge.hu) to arrange a private channel. Keep sensitive details out of public issues.

Include the module version, Go version, a minimal reproducer using synthetic data, expected and actual results, and likely impact. Omit credentials, passenger details, driver identifiers and real trip histories.

Reports about arithmetic overflow, currency isolation, inconsistent settlement or unbounded processing are welcome. Include relevant policy settings and the time zone for time-sensitive cases.

## Integration boundaries

Load tariffs, commission settings, currency registrations and route estimates from trusted sources. Limit the number of submitted meter intervals at the application boundary. Treat meter flags as review signals. Preserve the policy version, timestamp and input units alongside each stored result so it can be reproduced.
