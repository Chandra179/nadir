# Nadir Focus

The dashboard uses the Tailwind theme in [src/styles/index.css](src/styles/index.css).
Use these names in components so that changes apply across chat, sign-in and settings.

| Role | Token | Color |
| --- | --- | --- |
| Workspace and dialogs | white | `#FFFFFF` |
| Sidebar and code | panel | `#FAFAFA` |
| Headings and answers | ink | `#182236` |
| Supporting text and icons | muted | `#59667E` |
| Primary actions, focus and citations | accent | `#3657E7` |
| Primary hover | accent-dark | `#2844C2` |
| User messages | wash | `#E8F3FF` |
| Dividers and input borders | line | `#DFE4ED` |
| Errors and destructive actions | danger | `#B42335` |

## Layout and interaction

- Keep the workspace free of a top navigation bar. The left sidebar uses 264 px by default and 60 px collapsed. Drag the divider or use the left and right arrow keys to adjust it between 208 and 420 px. Double-click to reset. The history icon expands the sidebar.
- At 880 px and below, the menu button opens a modal drawer. Escape, an outside click or choosing a destination dismisses it.
- Center the question box on a new chat. During conversation, keep the composer below the scrolling answers. Limit the reading column to 720 px.
- Use the system sans stack with Inter when available. Reserve monospace for technical details. User messages use 15 px in right-aligned bubbles, answers use 16 px and secondary controls use 13–14 px.
- Pair icon-only actions with accessible names and tooltips. Use the shared [Lucide icons](src/components/Icon.tsx) and retain [their license](src/components/LUCIDE-LICENSE).

## Fold

Use [the Fold SVG](public/nadir-fold.svg) for the browser tab and the shared
NadirMark component for app branding. The white N folds into ice blue
(`#E8F3FF`) on cobalt (`#3657E7`). Keep the square proportions and built-in padding.
