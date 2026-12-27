# 40. Page check after a deploy, and previews of branches

**Page check** (`check_path`). After a deploy the panel opens one page through nginx of this server.
- If it fails, the release from before comes back, the stored commit stays the old one, the failed release is deleted and the job fails. A push raises an alert as well.
- If the page failed before the deploy already, or there is no release from before, the new release stays live and the job says so.
- The release to go back to survives even when only one release is kept.
- **Not undone:** changes that the deploy made to the database. The message says so.

**Branch or tag.** Git prefers a tag when a branch has the same name. The fetch does the opposite, because whoever may not push to a protected branch can often push a tag. A tag counts
only when the server says that there is no such branch.

**Previews.** A push to another branch creates a site of its own, a deleted branch deletes it. Only administrators switch that on or create one by hand.
- It is a staging copy (`parent_id`, never indexed) at `<branch>.<domain of the previews>` with one generated login. It takes over the settings, but no redirects, mail, workers,
  scheduled commands, logins or other domains. Files that visitors uploaded stay behind; only config files below the shared paths are copied.
- **It must not reach the live database.** With copied databases, variables and config files point at the copies. Otherwise everything that names a database, looks like the
  address of one or holds the known password is left out, and so are build steps that migrate. A config file with access to a second database stays behind, and so do nginx settings
  with it. A start command with it refuses the preview. A foreign database behind an unusual name with a plain password is not recognised.
- Other services in the variables, such as a Redis or a queue elsewhere, mail and payment, are shared with the live site.
- **Whoever may push a branch runs code with copies of the site's other secrets.** Only signed push events of the repository itself count, never pull requests, so forks can't
  start one. Give push access only to people who may know these secrets.
- The deploy key isn't copied. The root agent lends that of the original to the fetch service (`key_of`), and the panel names the original only from its table of previews and only for
  the same repository. New host keys are remembered for the preview alone and count for hosts that the original doesn't know.
- At the limit a push is refused with an alert. Replacing the oldest preview would let one person throw out what others are looking at.
- Pushes create at most three times that limit in a week and site, and previews of a site request at most 10 certificates a week. `settings` keeps the times, because jobs and
  previews are deleted. An administrator can create more by hand.
- Branches of Dependabot and Renovate (`dependabot/`, `renovate/`) get none by themselves: they would run new versions of packages with the secrets before anybody has looked.
- A preview is deleted some days after the last push, with its databases and without a stay in the trash, and also once its original is in the trash.
- HTTPS: a stored wildcard certificate that covers the name is used, and it stays when the last preview goes. Otherwise one certificate is requested when the site is created, if its name leads here. Later pushes request none.
- Use a separate domain for previews if the site sets cookies for its whole domain: a preview below it can read and set them.

**Domain check** runs only when somebody asks, ends after 5 seconds and stores nothing. The DKIM selector can't be found through DNS, so it is only known for some mail providers.
