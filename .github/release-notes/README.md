# NetStar release notes

Add a Markdown file named after the full release tag, such as [v0.85.1-netstar.1.md](v0.85.1-netstar.1.md), before building that revision. Describe the changes since the previous NetStar release, who can use them, and any upgrade or rollback steps. Lead with Chinese and include a short English summary. Use absolute links to the relevant pull requests.

The workflow reads the file from the build commit. It adds the heading, comparison, upstream release, installation, checksums, source and license links. Keep HTML comments out of the file so the release markers stay unique.

Without a file, the publisher lists recent changes from the first-parent history and links the full comparison. It separates upstream changes from fork changes and skips documentation and workflow maintenance. Only published stable NetStar releases on the branch qualify as a previous version.

Editing notes alone does not build images or rewrite published releases. Update an existing release body separately, preserving its image digests and release markers.
