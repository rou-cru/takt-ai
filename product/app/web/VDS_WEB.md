# VDS: Web Surface Profile (Takt AI)

**Surface:** public product website at `takt-ai.roura.xyz`.

## 1. Purpose and extension contract

This profile applies [brand.md](../../brand.md) to the public website, a sibling of `roura.xyz`.

| Contract field | Surface application |
| --- | --- |
| Users and tasks | Engineers deciding whether Takt fits their work, installing it, and looking up a command. |
| Brand assets | Canonical logo per [brand.md](../../brand.md) §4 beside the `Takt AI` wordmark in the header. |
| Principles | `B01`, `B03`, `B05`, `B08`. |
| Tokens | Dark theme only; petrol accent from [brand.md](../../brand.md) §5.2 and neutrals per `PR-WEB-2`. |
| Language | English. |

## 2. Requirements

| ID | Requirement |
| --- | --- |
| PR-WEB-1 | The website presents the product first: each page leads with one idea, shows it, and links to reference documentation instead of embedding it. |
| PR-WEB-2 | Canvas, surfaces, borders, and text use the neutral scale of `roura.xyz` instead of Mineral `N`, so both sites read as one family. This is the only departure from the shared palette. |
| PR-WEB-3 | Accent, focus, and primary actions use Petrol `P`; breaking changes use Warning `A`. |
| PR-WEB-4 | Claims describe shipped behavior. Capabilities that are specified but not implemented are never presented as available. |
| PR-WEB-5 | Agents, enforced limits, reference pages, and releases are read from their owning source when the site is built, never copied into it. |
| PR-WEB-6 | Illustrative runs are labeled as examples. |
| PR-WEB-7 | Motion conveys the sequence of work, can be paused, and yields to the reader's reduced-motion preference by showing the final state. |
| PR-WEB-8 | Every page declares its own title, description, and canonical URL. Structured data relates the project to `roura.xyz`; visible pages link to that site without a personal signature. |

## 3. Acceptance evidence

| ID | Evidence |
| --- | --- |
| PR-WEB-E1 | Every page passes automated accessibility checks and fits a 390-pixel viewport without horizontal scrolling. |
| PR-WEB-E2 | Every internal link resolves, and every published install command appears in the repository documentation. |
