---
title: Use your AI assistant
description: Teach your AI assistant to describe, check and publish data products with the KHoist skill.
---

KHoist has a skill for AI assistants: a short text that tells yours how KHoist works. With it, the assistant
writes a product description, checks it, and helps you find out why a product isn't ready.
Without it, the assistant has to guess, because KHoist's `v1alpha1` API is too new for it to know.

## Install the skill

It is a plugin in our [marketplace](https://github.com/devantler-tech/agent-plugins). Choose your tool:

**Claude Code** (2.1.275 or later), in a session:

```text
/plugin install khoist --marketplace devantler-tech/agent-plugins
```

**GitHub Copilot CLI**, in a terminal:

```bash
copilot plugin marketplace add devantler-tech/agent-plugins
copilot plugin install khoist@devantler-plugins
```

**Codex**, in a terminal:

```bash
codex plugin marketplace add https://github.com/devantler-tech/agent-plugins.git
codex plugin add khoist@devantler-plugins
```

**Cursor**, in a terminal with Node.js:

```bash
npx skills add devantler-tech/agent-plugins --skill khoist --agent cursor
```

For VS Code and other tools, see the
[installation guide](https://github.com/devantler-tech/agent-plugins/blob/main/docs/installation.md).

If your assistant can open web links, give it the
[plain-text KHoist documentation index](/llms.txt) to find the current setup, publishing and API guides.

## Try it

Start in an empty folder, and describe your API in your own words. For example:

> Our team runs an API with the number of bicycles per hour for each counting station. It is version 2.1.0.
> Describe it as a data product with KHoist, and check that the description is correct.

The assistant asks for the addresses it needs, writes `product.yaml` and runs the
[check](/guides/check-declarations/). That needs [Go](https://go.dev/dl/), but no cluster or account.

## Before you publish

- **Read the description yourself.** The check finds mistakes in the form. It can't know whether the owner, the
  addresses and the text are right.
- **Keep passwords and data out of it,** also out of what you tell the assistant. Everybody who can open the
  registry can read a description.
- **You decide when a cluster changes.** The skill tells the assistant to ask first, and to name the cluster.

Then [publish the product](/guides/publish-an-api/#publish-to-kubernetes).
