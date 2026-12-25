# 2. One PHP-FPM master per site
Not pools in a shared root master: separate OPcache, separate cgroup, no root process that parses site-influenced config. The memory of idle
sites is handled by socket activation. Cost: more units, a few MB per active site.
