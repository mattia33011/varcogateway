// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// The pages of the documentation. `file` is a Markdown file of the repository;
// `section` is one of its second-level headings (`""` is the text before the
// first one), and without it the page is the whole file. `since` is the version that
// brought the file or the section: the site of an older one is built without the page.
// `head` and `description` are what a search engine shows.
export const groups = [
  {
    title: "Get started",
    pages: [
      {
        slug: "introduction", title: "Introduction", file: "README.md", section: "",
        head: "What Varco is: API keys for the Gateway API",
        description: "Varco is an open source panel and controller that publishes APIs on the Kubernetes Gateway API and protects them with API keys. What it does, and what it is not.",
      },
      {
        slug: "requirements", file: "README.md", section: "Requirements",
        head: "Requirements: Kubernetes and a Gateway",
        description: "What Varco needs: Kubernetes 1.30 or later, the Gateway API CRDs with ListenerSet, agentgateway or Envoy Gateway, and an OIDC provider, with the versions that were tested.",
      },
      {
        slug: "install", file: "README.md", section: "Install",
        head: "Install Varco with Helm on Kubernetes",
        description: "Install Varco with its Helm chart: the namespace, the OIDC client secret, a values.yaml for your Gateway and hosts, and who can use the panel.",
      },
      {
        slug: "open-the-panel", file: "README.md", section: "Open the panel",
        head: "Open the Varco panel",
        description: "Reach the Varco panel with a port-forward to try it, or publish it at an address of your own, and sign in with your OIDC provider.",
      },
      {
        slug: "first-api", file: "README.md", section: "A first API",
        head: "Protect a Kubernetes Service with an API key",
        description: "Step by step: expose a Kubernetes Service through the Gateway API, protect it with an API key, and call it. A call without the key gets a 401.",
      },
    ],
  },
  {
    title: "Use Varco",
    pages: [
      {
        slug: "manage-apis", file: "docs/using-varco.md", section: "Manage APIs",
        head: "Publish and manage APIs on the Gateway API",
        description: "Create, deploy, move and withdraw APIs on a Kubernetes Gateway with Varco: address, Backend, protection, rate limit, and what each state means.",
      },
      {
        slug: "consumers-and-keys", file: "docs/using-varco.md", section: "Consumers and Keys",
        head: "Create, rotate and revoke API keys",
        description: "Give each application its own API keys on Kubernetes: create a Consumer, grant access to an API, rotate a key without downtime, and revoke it.",
      },
      {
        slug: "access-requests", file: "docs/using-varco.md", section: "Access requests",
        head: "API access requests for developers",
        description: "Let developers ask for access to an API and create their own key once an approver says yes. Who sees and decides what comes from Kubernetes RBAC.",
      },
      {
        slug: "gitops", file: "docs/using-varco.md", section: "kubectl and GitOps",
        head: "Manage APIs with kubectl and GitOps",
        description: "APIs, Consumers and Keys in Varco are Kubernetes resources: write them as YAML, apply them with kubectl or a GitOps tool, and keep one owner.",
      },
      {
        slug: "ai-assistant", file: "docs/using-varco.md", section: "From an AI assistant", since: "0.3.0",
        head: "Manage Varco from Claude Code and AI assistants",
        description: "Add the Varco skill with npx skills add and let Claude Code inspect and change your APIs with kubectl, within your own Kubernetes permissions.",
      },
      {
        slug: "troubleshooting", file: "docs/using-varco.md", section: "Troubleshooting",
        head: "Troubleshoot an API in error",
        description: "What each reason of a Varco API in Error or Waiting means, from hostInUse to referenceGrantMissing and probeFailed, and what to do about it.",
      },
    ],
  },
  {
    title: "Operate",
    pages: [
      {
        slug: "https-hosts", file: "README.md", section: "HTTPS hosts",
        head: "HTTPS hosts and certificates",
        description: "Serve an API over HTTPS with Varco and a certificate you provide, for example from cert-manager. Varco checks what the Gateway really serves.",
      },
      {
        slug: "dedicated-hosts", title: "Dedicated hosts", file: "docs/dedicated-hosts.md",
        head: "Why a host needs its own ListenerSet",
        description: "Varco takes a whole host on the Gateway with a ListenerSet. Why nothing else may serve that host, and what happens when another route does.",
      },
      {
        slug: "upgrade", file: "README.md", section: "Upgrade, data and backup",
        head: "Upgrade Varco and back up its data",
        description: "Upgrade Varco with Helm, what happens to the CRDs and the panel meanwhile, where its data is, and how to copy it as a backup.",
      },
      {
        slug: "uninstall", file: "README.md", section: "Uninstall",
        head: "Uninstall Varco cleanly",
        description: "Remove Varco from a cluster in the right order, so that its finalizers can take away the routes, policies and keys that it generated.",
      },
      {
        slug: "security-and-limits", file: "README.md", section: "Security and limits",
        head: "Security and limits",
        description: "What Varco protects and what it does not: permissions, how API keys are stored as hashes, the history, and what was tested on a real cluster.",
      },
      {
        slug: "limits", title: "Limits in detail", file: "docs/limits.md", since: "0.2.0",
        head: "Limits in detail, with measurements",
        description: "How Varco behaves in the cases that matter for security: address changes, policies of others, key revocation. What was measured, and what was not tried.",
      },
    ],
  },
  {
    title: "Reference",
    pages: [
      {
        slug: "helm-chart", title: "Helm chart", file: "deploy/chart/README.md",
        head: "Helm chart reference: values and permissions",
        description: "Reference of the Varco Helm chart: every value, the Kubernetes permissions it asks for and why, the Roles for people, upgrade and uninstall.",
      },
      {
        slug: "k3d", title: "Try it on k3d", file: "docs/install-k3d.md",
        head: "Try Varco on a local k3d cluster",
        description: "Run Varco on your laptop from nothing: a k3d cluster with the Gateway API, agentgateway and Dex, then a first API protected with a key.",
      },
    ],
  },
];

// Second-level headings left out on purpose. Any other heading that no page
// shows fails the build, so a new section cannot go missing.
export const skipped = { "README.md": ["More documentation", "Manage it from an AI assistant"] };
