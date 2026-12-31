# What to take care of

The details for running a server with BulwarkCP. What it can't do is listed under [known limits](limits.md).

## Signing in
- Passkeys need a hostname with HTTPS, or `localhost`; they don't work at an IP address.
- Passwords need 12 characters with an upper and a lower case letter, a digit and a special character.
- Changes to sign-in data and accounts always ask again, also when you switched that off for other actions.

## Backups
- A restore over the live files takes the site offline until it is done. Restoring the panel ends all API tokens and connections of AI apps.
- They cover sites, their databases and, with a backup plan of its own, each Docker stack. **The panel itself needs a plan, too**, under Backups, Panel: accounts,
  settings and all stored secrets. Use a target that only you can reach.
- That backup has a password of its own. On a new server you need it together with the address and access data of the target: install the panel, run
  `sudo bulwarkcp restore-panel`, then start the setup of sites and stacks in the panel.
- The backup password is shown once. Without it nobody can open the backups.
- A backup on the same server is lost with the server. Try a restore before you need one.
- Under Backups, Targets, a target can be checked every week or every month, off by default. A check looks for damage, reads a part of the data back (all of it in
  about three months), and reads the newest snapshot of each site in full, its database dumps included. If something is wrong, there is an alert. A storage provider may charge for the download.
- A ZIP without a password can be read by anybody who gets the file, database included. Set one before you send ZIPs to a cloud drive. Windows itself can't open
  the encrypted ones; 7-Zip can. From version 25 on it leaves out links to other folders of the site unless you add `-snld`; a restore in the panel brings them back.
- An SFTP target, such as a Hetzner Storage Box or a NAS, takes snapshots only, no ZIP files. When you add it, compare the key that the server shows with the one from
  its provider. If the server gets a new key later, backups stop until you add the target again: that is on purpose.
- With a key instead of a password for SFTP, a restore on a new server makes a new key. Add its public line at the storage before you go on.
- Every ZIP is a full backup and takes that much space each time. Snapshots need far less.
- Google Drive and OneDrive need a free app that you register there yourself. A Google app in the state "Testing" loses access after a week, so publish it.

## Automatic DNS
- Certificates, DNS accounts: the panel creates the A and AAAA records of a domain and follows when the address of the server changes. A record that already leads
  here is taken over; one that leads elsewhere is never changed.
- Behind a router, enter the public address in the settings. If it changes, switch on the lookup instead: every 5 minutes the panel asks Cloudflare
  (`https://1.1.1.1/cdn-cgi/trace`), which sees the address of the server. It is off by default. Mention it in your privacy documents if you need to.
- After a change of the address, visitors can get the old one for up to 5 minutes, or longer if the record was made by somebody else with a longer time.
- Taking a domain from the list leaves its records at the provider.

## Customers
- The storage limit stops uploads, new sites and backups by hand, but SFTP and the sites can write past it; an hourly check alerts you. Switch on "Storage limits in
  the file system" to stop that, too. It needs ext4 or XFS.
- Nobody has to prove that a domain is theirs; a free name goes to whoever adds it first.
- Deleting an account takes its sites offline and keeps them. Taking a single site away from a customer leaves it online.

## Page cache
- Only visitors without a sign-in or an unknown cookie get stored pages. An app that shows different pages by language, device or address has to say so
  with `Vary` or `Cache-Control: private`; otherwise visitors can see the page of another language or device.
- The panel clears the cache after deploys, restores and changes in its file browser. After a change by SFTP or in the database, use "Clear cache" or wait.
- Clear it, too, when a page has become private. Otherwise visitors may see the old one for up to 5 minutes after its time is over.

## Not locking yourself out
- Keep SSH access. The tunnel always works, even when the hostname or certificate of the panel doesn't.
- Your own address has changed and the panel answers 403? Open it through an SSH tunnel and `http://localhost:8443`, then add the new address under Settings, Access.
- The panel is open only for devices of the VPN and the VPN doesn't connect? The SSH tunnel and `http://localhost:8443` work without it. `sudo systemctl restart bulwarkcp-vpn` brings the VPN up again, `journalctl -u bulwarkcp-vpn` says what is wrong.
- Lost a phone with the VPN on it? Delete the device under VPN: it is out at once. Until then a finder gets as far as the sign-in.
- Lost the secret address of the panel? `sudo bulwarkcp entrance` shows it, `sudo bulwarkcp entrance off` switches it off.
- The panel refuses to block your own address, but your address can change. Way back on the console of your hosting provider: `sudo bulwarkcp clear-blocks`.
- Blocking countries for websites, too, can stop certificates from renewing, because Let's Encrypt checks from several countries.
- Country blocks go by where a network is registered. A VPN gets around them.

## Attacks on the sites
- New WordPress, TYPO3 and Drupal sites limit how often a visitor can send the sign-in form: 10 times a minute, 30 for WordPress, whose app and Jetpack use the same way in. For Symfony and your own apps, enter the path under
  Settings, Access of the site. Raise the limit for sites behind a proxy such as Cloudflare, where many visitors share an address.
- WordPress sites from before version 0.1.3 keep their old rules until you press "Protect these sites" under Security. A plugin that needs its own PHP file in a
  folder such as `wp-content/cache` stops working then; remove the rule from the nginx rules of the site if you have one.
- The check for known holes under Security covers Composer projects only. It doesn't install anything: update with Composer. Plugins of WordPress aren't in the list, so
  keep them up to date.

## Updates
- Setting PHP back after errors reopens the security holes that the update closed. You get a critical alert; fix the site, then update again.
- The panel stays within a PHP version, for example 8.4. Moving to 8.5 is your decision, for each site.
- Some updates need a restart of the server. The panel tells you. Choose an hour under Settings, and it restarts on its own at that time, only when an update needs it.
- Kernel modules that websites don't need are blocked, because holes in them made local users root. If a VPN with IPsec or special network
  hardware needs one later, see `/etc/modprobe.d/bulwarkcp.conf`.
- If HTTP/2 or HTTP/3 has a security hole without an update, switch it off for all sites under Settings.
- Node.js isn't updated automatically.

## Running it
- Don't edit files that say "Managed by BulwarkCP": the panel writes them again.
- Commands that were due while the server was off are made up only if you choose that for the command.
- Removing the package keeps your sites, their certificates and the key.
- A certificate request that fails is repeated once a day for a month; "Try again" repeats it at once. Names such as `shop.local` never get one, because no public authority can
  check them. Settings, Certificates switches requests for new sites off; a site's overview switches off its HTTPS.
- The monthly traffic under Monitoring is what the network cards count. The bill of your hoster can differ, for example when traffic inside its network is free.
- Scheduled commands and deploys of a site have their home folder in `home`, which the website can't read. Move the sign-in files of Composer or npm there if you kept
  them in `tmp`.
- The log check is one more pair of eyes. A single successful attack can stay below what it reports.

## Privacy
- The panel sets no tracking cookies and loads nothing from third parties. Traffic statistics don't store addresses.
- The panel shows email addresses shortened, such as `ar***z@g***l.com`, so that screenshots don’t give them away. The account menu shows whole ones for some minutes, the users page a single one. Files, site logs, the terminal, messages that are sent out and the API hold them in full.
- Backups on Google Drive or OneDrive hold the personal data of your sites. Snapshots and ZIPs with a password are encrypted before they leave the server.
- Nothing goes to an AI provider until you install the LLM Module, enter a key and agree, for each provider and for the assistant and the log check separately.
  The panel shows before that what is sent and what the provider says about storage and training. Check whether you may send that data.
- The assistant sends what you ask about: also log lines, files of a site that you allow it to read, and the summary in the report if you switch it on. Addresses and
  known passwords are masked.
- The check for known holes sends the names of PHP packages from packagist.org there once a day, never names of sites, versions or private packages. It is off until you
  switch it on.
- The log check sends only numbers and fixed words: no log line, address, name, domain or path.
- Google's free tier may use what you send for training. In the EEA, Switzerland and the UK use a Google project with billing.
- The processor test of the benchmark publishes its result on geekbench.com. It is off until you choose it.
- Server logs and lists of blocked addresses hold IP addresses. Mention that in your privacy policy.
- An alert about a sign-in with an unknown browser keeps the email address of the account, the IP address, the kind of browser and the time for 180 days after it ends, and sends
  them to the channels you have chosen. You can switch these alerts off under Settings.
