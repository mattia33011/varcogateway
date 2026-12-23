// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// The pages of the documentation. `file` is a Markdown file of the repository;
// `section` is one of its second-level headings (`""` is the text before the
// first one), and without it the page is the whole file. `since` is the version that
// brought the file or the section: the site of an older one is built without the page.
export const groups = [
  {
    title: "Get started",
    pages: [
      { slug: "introduction", title: "Introduction", file: "README.md", section: "" },
      { slug: "requirements", file: "README.md", section: "Requirements" },
      { slug: "install", file: "README.md", section: "Install" },
      { slug: "open-the-panel", file: "README.md", section: "Open the panel" },
      { slug: "first-api", file: "README.md", section: "A first API" },
    ],
  },
  {
    title: "Use Varco",
    pages: [
      { slug: "manage-apis", file: "docs/using-varco.md", section: "Manage APIs" },
      { slug: "consumers-and-keys", file: "docs/using-varco.md", section: "Consumers and Keys" },
      { slug: "access-requests", file: "docs/using-varco.md", section: "Access requests" },
      { slug: "gitops", file: "docs/using-varco.md", section: "kubectl and GitOps" },
      { slug: "ai-assistant", file: "docs/using-varco.md", section: "From an AI assistant", since: "0.3.0" },
      { slug: "troubleshooting", file: "docs/using-varco.md", section: "Troubleshooting" },
    ],
  },
  {
    title: "Operate",
    pages: [
      { slug: "https-hosts", file: "README.md", section: "HTTPS hosts" },
      { slug: "dedicated-hosts", title: "Dedicated hosts", file: "docs/dedicated-hosts.md" },
      { slug: "upgrade", file: "README.md", section: "Upgrade, data and backup" },
      { slug: "uninstall", file: "README.md", section: "Uninstall" },
      { slug: "security-and-limits", file: "README.md", section: "Security and limits" },
      { slug: "limits", title: "Limits in detail", file: "docs/limits.md", since: "0.2.0" },
    ],
  },
  {
    title: "Reference",
    pages: [
      { slug: "helm-chart", title: "Helm chart", file: "deploy/chart/README.md" },
      { slug: "k3d", title: "Try it on k3d", file: "docs/install-k3d.md" },
    ],
  },
];

// Second-level headings left out on purpose. Any other heading that no page
// shows fails the build, so a new section cannot go missing.
export const skipped = { "README.md": ["More documentation", "Manage it from an AI assistant"] };
