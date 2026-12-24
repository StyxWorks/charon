/**
 * Files GitHub issues from docs/issues/*.md. Called from actions/github-script in
 * .github/workflows/docs-to-issues.yml, which supplies `github`, `context` and `core`.
 *
 * A file is filed at most once. Every new issue carries a hidden source marker with the
 * file path. Before filing, all existing issues (open and closed, read with the paginated
 * REST list API rather than the search index, which lags) are matched in this order:
 *   1. marker: an issue whose body carries the marker for this path;
 *   2. footer: an issue filed by the earlier workflow (no marker) whose "Auto-created from"
 *              footer links this path.
 * Both keys name the path, so two docs with the same title never block each other.
 *
 * If existing issues cannot be listed, the run fails and nothing is filed.
 */
'use strict';

const fs = require('fs');
const path = require('path');
const matter = require('gray-matter');

const ISSUE_DIR = 'docs/issues/';
const BOT_LOGIN = 'github-actions[bot]';
// Matches the key of the source marker only. The marker's HTML-comment wrapper is left out on
// purpose: a regex that spells out a tag-shaped comment trips CodeQL js/bad-tag-filter. Paths
// cannot contain whitespace, so \S+ stops before the closing " -->" of the marker.
const MARKER_RE = /docs-to-issues:source=(\S+)/;
const FOOTER_RE = /\*Auto-created from \[[^\]]*\]\(https:\/\/github\.com\/[^/\s]+\/[^/\s]+\/blob\/[0-9a-f]+\/(docs\/issues\/[^)\s]+\.md)\)\*/;

const LABEL_COLORS = {
  testing: 'BFD4F2',
  feature: 'A2EEEF',
  enhancement: '84B6EB',
  bug: 'D73A4A',
  documentation: '0075CA',
  backend: '1D76DB',
  frontend: '5EBEFF',
  security: 'EE0701',
  ui: '7057FF',
  caddy: '1F6FEB',
  'needs-triage': 'FBCA04',
  acl: 'C5DEF5',
  regression: 'D93F0B',
  'manual-testing': 'BFD4F2',
  'bulk-acl': '006B75',
  'error-handling': 'D93F0B',
  'ui-ux': '7057FF',
  integration: '0E8A16',
  performance: 'EDEDED',
  'cross-browser': '5319E7',
  plus: 'FFD700',
  beta: '0052CC',
  alpha: '5319E7',
  high: 'D93F0B',
  medium: 'FBCA04',
  low: '0E8A16',
  critical: 'B60205',
  architecture: '006B75',
  database: '006B75',
  'post-beta': '006B75'
};

/** Hidden HTML comment appended to every issue this workflow creates. */
function sourceMarker(filePath) {
  return `<!-- docs-to-issues:source=${filePath} -->`;
}

/** Returns why a path must not be read, or null when it may be read. */
function rejectIssueFile(filePath) {
  if (path.posix.normalize(filePath) !== filePath) {
    return 'path is not a normalised relative path';
  }
  if (!filePath.startsWith(ISSUE_DIR) || !filePath.endsWith('.md')) {
    return 'path is not a markdown file under docs/issues/';
  }
  if (filePath.startsWith('docs/issues/created/') || filePath.includes('_TEMPLATE') || filePath.includes('README')) {
    return 'path is excluded (created/, template or README)';
  }
  // Whitespace would end the marker key early, and < or > could close or open the marker's
  // HTML comment, so such a path could not be matched back to its issue.
  if (/[\s<>]/.test(filePath)) {
    return 'path contains whitespace, < or > which would break the source marker';
  }
  // The file must be a regular file whose real location is its own literal path under the
  // real docs/issues directory, so no symbolic link on the way can redirect the read.
  let stat;
  let realRoot;
  let realFile;
  try {
    if (fs.lstatSync('docs/issues').isSymbolicLink()) {
      return 'docs/issues is a symbolic link';
    }
    stat = fs.lstatSync(filePath);
    realRoot = fs.realpathSync('docs/issues');
    realFile = fs.realpathSync(filePath);
  } catch (error) {
    return 'file does not exist';
  }
  if (!stat.isFile()) {
    return 'entry is a symbolic link or not a regular file';
  }
  if (realFile !== path.join(realRoot, filePath.slice(ISSUE_DIR.length))) {
    return 'path resolves through a symbolic link';
  }
  return null;
}

/** Parses an issue file: frontmatter > first H1 > filename for the title. */
function parseIssueFile(filePath) {
  const content = fs.readFileSync(filePath, 'utf8');
  const { data: frontmatter, content: body } = matter(content);

  let title = frontmatter.title;
  if (!title) {
    const h1Match = body.match(/^#\s+(.+)$/m);
    title = h1Match ? h1Match[1] : path.basename(filePath, '.md').replace(/-/g, ' ');
  }

  const labels = [...(frontmatter.labels || [])];
  if (frontmatter.priority) labels.push(frontmatter.priority);
  if (frontmatter.type) labels.push(frontmatter.type);

  return {
    title,
    body: body.trim(),
    labels: [...new Set(labels)],
    assignees: frontmatter.assignees || [],
    milestone: frontmatter.milestone,
    parent_issue: frontmatter.parent_issue,
    create_sub_issues: frontmatter.create_sub_issues || false
  };
}

/** Extracts sub-issues from H2 sections. */
function extractSubIssues(body, parentLabels) {
  const sections = [];
  let currentSection = null;
  let currentBody = [];

  for (const line of body.split('\n')) {
    const h2Match = line.match(/^##\s+(?:Sub-Issue\s*#?\d*:?\s*)?(.+)$/);
    if (h2Match) {
      if (currentSection) {
        sections.push({ title: currentSection, body: currentBody.join('\n').trim(), labels: [...parentLabels] });
      }
      currentSection = h2Match[1].trim();
      currentBody = [];
    } else if (currentSection) {
      currentBody.push(line);
    }
  }

  if (currentSection) {
    sections.push({ title: currentSection, body: currentBody.join('\n').trim(), labels: [...parentLabels] });
  }

  return sections;
}

/**
 * Builds lookup maps from a list of issues (any state). Each map goes from a source path to
 * the issue number. The first issue seen wins for a path.
 */
function indexExistingIssues(issues) {
  const index = { byMarker: new Map(), byFooter: new Map() };
  const remember = (map, key, number) => {
    if (!map.has(key)) map.set(key, number);
  };

  for (const issue of issues) {
    // Only bot-authored issues count, so a human who quotes a marker or footer cannot block a file.
    if (issue.pull_request || issue.user?.login !== BOT_LOGIN) continue;
    const body = issue.body || '';

    const marker = body.match(MARKER_RE);
    if (marker) {
      remember(index.byMarker, marker[1], issue.number);
      continue;
    }
    // Issues filed before markers existed have only the footer.
    const footer = body.match(FOOTER_RE);
    if (footer) remember(index.byFooter, footer[1], issue.number);
  }

  return index;
}

/** Returns { number, matchedBy } when the file already has an issue, otherwise null. */
function findExistingIssue(filePath, index) {
  if (index.byMarker.has(filePath)) {
    return { number: index.byMarker.get(filePath), matchedBy: 'marker' };
  }
  if (index.byFooter.has(filePath)) {
    return { number: index.byFooter.get(filePath), matchedBy: 'footer' };
  }
  return null;
}

/** Lists every issue in the repository, open and closed, following all pages. */
async function listAllIssues(github, context) {
  return github.paginate(github.rest.issues.listForRepo, {
    owner: context.repo.owner,
    repo: context.repo.repo,
    state: 'all',
    per_page: 100
  });
}

/**
 * Files each docs/issues file as an issue unless it is already filed.
 *
 * Inputs (env): FILES_JSON (array of repo-relative paths), DRY_RUN ('true' or other),
 * MANUAL_FILE (set when the run was started with a file_path input).
 * Outputs: created_count, created_issues, skipped_issues, errors.
 */
async function run({ github, context, core, env }) {
  const files = JSON.parse(env.FILES_JSON || '[]');
  const isDryRun = env.DRY_RUN === 'true';
  const manualFile = env.MANUAL_FILE || '';
  const createdIssues = [];
  const skippedIssues = [];
  const errors = [];
  let listingFailed = false;

  const ensureLabel = async (name) => {
    try {
      await github.rest.issues.getLabel({ owner: context.repo.owner, repo: context.repo.repo, name });
    } catch (e) {
      if (e.status === 404) {
        await github.rest.issues.createLabel({
          owner: context.repo.owner,
          repo: context.repo.repo,
          name,
          color: LABEL_COLORS[name.toLowerCase()] || '666666'
        });
        console.log(`Created label: ${name}`);
      }
    }
  };

  if (files.length === 0) {
    console.log('No issue files to process');
  } else {
    let index = null;
    try {
      index = indexExistingIssues(await listAllIssues(github, context));
    } catch (error) {
      // Filing without knowing what already exists is how duplicates happen, so stop here.
      listingFailed = true;
      errors.push({ file: '(existing issues)', error: `could not list existing issues: ${error.message}` });
    }

    const toProcess = listingFailed ? [] : files;
    for (const filePath of toProcess) {
      console.log(`\nProcessing: ${filePath}`);

      const rejection = rejectIssueFile(filePath);
      if (rejection) {
        console.error(`  Refused: ${rejection}`);
        errors.push({ file: filePath, error: rejection });
        continue;
      }

      try {
        const parsed = parseIssueFile(filePath);
        console.log(`  Title: ${parsed.title}`);
        console.log(`  Labels: ${parsed.labels.join(', ')}`);

        const existing = findExistingIssue(filePath, index);
        if (existing) {
          console.log(`  Already filed as #${existing.number} (matched by ${existing.matchedBy}); skipping`);
          skippedIssues.push({ file: filePath, title: parsed.title, issueNumber: existing.number, matchedBy: existing.matchedBy });
          continue;
        }

        if (isDryRun) {
          console.log('  [DRY RUN] Would create issue');
          createdIssues.push({ file: filePath, title: parsed.title, dryRun: true });
          continue;
        }

        for (const label of parsed.labels) {
          await ensureLabel(label);
        }

        const footer = `\n\n---\n*Auto-created from [${path.basename(filePath)}](https://github.com/${context.repo.owner}/${context.repo.repo}/blob/${context.sha}/${filePath})*`;
        const issueResponse = await github.rest.issues.create({
          owner: context.repo.owner,
          repo: context.repo.repo,
          title: parsed.title,
          body: `${parsed.body}${footer}\n${sourceMarker(filePath)}`,
          labels: parsed.labels,
          assignees: parsed.assignees
        });

        const issueNumber = issueResponse.data.number;
        console.log(`  Created issue #${issueNumber}`);
        // Later files in this run see this issue, so the same path cannot be filed twice.
        index.byMarker.set(filePath, issueNumber);

        if (parsed.create_sub_issues) {
          for (const sub of extractSubIssues(parsed.body, parsed.labels)) {
            for (const label of sub.labels) {
              await ensureLabel(label);
            }
            const subResponse = await github.rest.issues.create({
              owner: context.repo.owner,
              repo: context.repo.repo,
              title: `[${parsed.title}] ${sub.title}`,
              body: sub.body + `\n\n---\n*Sub-issue of #${issueNumber}*`,
              labels: sub.labels,
              assignees: parsed.assignees
            });
            console.log(`    Created sub-issue #${subResponse.data.number}: ${sub.title}`);
          }
        }

        if (parsed.parent_issue) {
          await github.rest.issues.createComment({
            owner: context.repo.owner,
            repo: context.repo.repo,
            issue_number: parsed.parent_issue,
            body: `Sub-issue created: #${issueNumber}`
          });
        }

        createdIssues.push({ file: filePath, title: parsed.title, issueNumber });
      } catch (error) {
        console.error(`  Error processing ${filePath}: ${error.message}`);
        errors.push({ file: filePath, error: error.message });
      }
    }
  }

  core.setOutput('created_count', createdIssues.length);
  core.setOutput('created_issues', JSON.stringify(createdIssues));
  core.setOutput('skipped_issues', JSON.stringify(skippedIssues));
  core.setOutput('errors', JSON.stringify(errors));

  if (errors.length > 0) {
    core.warning(`${errors.length} file(s) had errors`);
  }

  // A failed listing, or a manually requested file that is refused or fails, fails the run.
  if (listingFailed) {
    core.setFailed(errors[0].error);
  } else if (manualFile && errors.length > 0) {
    core.setFailed(`Manual file ${manualFile} was not processed: ${errors[0].error}`);
  }
}

module.exports = {
  run,
  sourceMarker,
  rejectIssueFile,
  parseIssueFile,
  extractSubIssues,
  indexExistingIssues,
  findExistingIssue
};
