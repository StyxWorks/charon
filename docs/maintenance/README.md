# Maintenance Documentation

This directory contains operational maintenance guides for keeping Charon running smoothly.

## Available Guides

### [Country Database Updates (GeoLite2)](geolite2-checksum-update.md)

**When to use:** A Docker build says "no country database", or the weekly database update failed

**Topics covered:**

- Where the bundled country database comes from
- The weekly update workflow and its pull request
- Why old copies are deleted, and when
- Fixing a failed build or a failed update

**Quick command:**

```bash
gh workflow run update-geolite2.yml --ref main
```

---

## Contributing

Found a maintenance issue not covered here? Please:

1. **Create an issue** describing the problem
2. **Document the solution** in a new guide
3. **Update this index** with a link to your guide

**Format:**

```markdown
### [Guide Title](filename.md)

**When to use:** Brief description of when this guide applies

**Topics covered:**
- List key topics

**Quick command:** (if applicable)
```

## Related Documentation

- **[Troubleshooting](../troubleshooting/)** — Common runtime issues and fixes
- **[Runbooks](../runbooks/)** — Emergency procedures and incident response
- **[Configuration](../configuration/)** — Setup and configuration guides
- **[Development](../development/)** — Developer environment and workflows
