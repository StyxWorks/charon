# Country Database Updates (GeoLite2)

Charon images include a country database, MaxMind's GeoLite2-Country. Access lists use it to allow or block visitors by country. This guide is for maintainers. It explains how the database gets into the image and what to do when something goes wrong.

Running Charon and only want a newer database? See [Country Access Lists Are Not Being Enforced](../troubleshooting/geoip-database.md).

## How It Works

Builds download **our own copy** of the database. Each copy is a [release in this repository](https://github.com/StyxWorks/charon/releases) named after the day MaxMind built the database, for example `geolite2-country-20261229`. Nobody needs to install these releases.

Two lines in the `Dockerfile` choose the copy. They always change together:

```dockerfile
ARG GEOLITE2_RELEASE_TAG=geolite2-country-20261229
ARG GEOLITE2_COUNTRY_SHA256=1aaba33184114816978b9b5997336a2139940ce54b1e2395fcc7bc2e8605dc11
```

A published copy never changes, so a new database from MaxMind cannot break a build. We do not download from the provider ([P3TERX/GeoLite.mmdb](https://github.com/P3TERX/GeoLite.mmdb)) during a build, because it replaces its file without notice and keeps only the last two.

A file that does not match the checksum is never used. What happens then depends on the build:

| Build | Database missing or wrong |
| --- | --- |
| CI (passes `REQUIRE_GEOIP_DB=true`) | The build fails and says why. |
| Your own `docker build` | The build prints a warning and makes an image without the database. Country lists are not enforced until you add one. |

## The Weekly Update

The workflow [`update-geolite2.yml`](../../.github/workflows/update-geolite2.yml) runs every Sunday at 2 AM UTC. It does this:

1. Downloads the provider's file and checks it: right kind of database, sensible size and date, and the same checksum as the provider's own release.
2. Publishes it as a new release, if that database has no release yet.
3. Opens a pull request into `development` that moves the two lines.
4. Deletes old copies (see [Old Copies Must Go](#old-copies-must-go)).

Review the pull request, wait for its checks, and merge it.

If a scheduled run fails, it opens an issue. Later failures are added to the same issue as comments. Builds keep working in the meantime, with the copy they already use.

### Start It by Hand

```bash
gh workflow run update-geolite2.yml --ref main
```

Running it again is always safe. If an earlier run stopped halfway, the next one finishes the work.

You can also run it on your own branch with `--ref <branch>`. It then only publishes the database. It opens no pull request and deletes nothing.

## Old Copies Must Go

MaxMind's license says that an old version must be destroyed within 30 days after a newer one comes out. The workflow therefore deletes a copy when both of these are true:

- the next newer database is at least 21 days old;
- `main`, `development` and `nightly` no longer use the old copy.

If a branch still uses it, the workflow keeps the copy and shows a warning with the branch names and the deadline. Bring the newer lines to those branches, then start the workflow again.

This also means that an old version of Charon, built from its source a few weeks later, no longer finds its database. Your own build still works, with the warning described above. You can [add a database yourself](../troubleshooting/geoip-database.md).

## When Something Goes Wrong

### A Build Says "no country database"

Look at the address in the message, and check whether that release exists:

```bash
gh release list --repo StyxWorks/charon --limit 1000 | grep geolite2-country
```

- **The release is missing, and the branch is old:** the copy was deleted. Merge `development` into the branch.
- **The release is missing, and the branch has the newest lines:** the copy was not published yet. Start the workflow with `--ref <branch>`.
- **The checksum does not match:** the two lines do not belong together. Set them again as shown below.
- **The release exists and the checksum is right:** the download failed. Run the build again.

### Move the Lines by Hand

Use the values that the workflow printed in the log of its **Publish** step:

```bash
scripts/ci/geolite2-release.sh pin --tag geolite2-country-YYYYMMDD --sha256 <checksum>
```

Then check that the database can be downloaded. This builds only that small part of the image:

```bash
docker build --target geoip-database --build-arg REQUIRE_GEOIP_DB=true .
```

### The Workflow Refuses the Provider's File

The log says which check failed. If the checksum differs from the provider's release, the provider may be in the middle of an update. Try again an hour later. If it keeps failing, look at the provider's repository before you do anything else, and never skip a check. If the file looks tampered with, follow [Security Incident Response](../security-incident-response.md).

### "holds a different file than the provider's"

The provider published two different files with the same build date. Our release cannot be changed, so nothing is updated. The next database gets a new date, and the workflow continues with that one.

## License

This product includes GeoLite Data created by MaxMind, available from <https://www.maxmind.com>.

The [GeoLite license](https://www.maxmind.com/en/geolite/eula) lets us share the database under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/), as long as we give this credit and delete old versions in time.
