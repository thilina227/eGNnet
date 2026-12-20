# eGNnet documentation

Technical documentation for developers and maintainers:

| Document | Covers |
|---|---|
| [Architecture](architecture.md) | System context, runtime architecture, backend modules, frontend, security and access model, background jobs, updates, build and release, future central tier |
| [Database design](database.md) | Conventions, ER diagrams, every table and column, lookup categories, indexes, migrations and seeding, data lifecycle, backup and restore |
| [Tech stack](tech-stack.md) | Languages, libraries and tools with the reasons for each, repository layout, developer set-up, tests, building, installer, CI/CD |
| [v0.2 roadmap](roadmap-v0.2.md) | Historical: the module plan used to close the gap with the old Java app (all modules delivered) |

## PDFs (`guides/`)

| File | What it is |
|---|---|
| [eGNnet-user-guide.pdf](guides/eGNnet-user-guide.pdf) | User guide for GN officers (English): installation, features and how to use them |
| [eGNnet-user-guide-sinhala.pdf](guides/eGNnet-user-guide-sinhala.pdf) | The same user guide in Sinhala |
| [eGNnet-technical-documentation.pdf](guides/eGNnet-technical-documentation.pdf) | Architecture and tech stack, printed |
| [eGNnet-database-design.pdf](guides/eGNnet-database-design.pdf) | Database design, printed |

The two user guide PDFs are built into the app (`help.go`) and open from **Help → User guide**
in the top bar, in the officer's current language. Tamil opens the English guide until a Tamil
guide exists. Replace the PDFs here when the guide changes; the next build picks them up.
