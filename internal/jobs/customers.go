package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"bulwarkcp/internal/features"
	"bulwarkcp/internal/store/db"
)

const customerStorageAlert = "customer-storage:"

func init() { Every("customer storage", time.Hour, checkCustomerStorage) }

// ErrDatabaseLimit is for a customer who has all the databases they may have.
var ErrDatabaseLimit = errors.New("the limit of databases is reached, ask your administrator for more")

// RoomForDatabase checks the limit of a customer in the transaction that adds a database. Others have none.
func RoomForDatabase(ctx context.Context, q *db.Queries, userID *int64) error {
	if userID == nil {
		return nil
	}
	customer, err := q.GetCustomer(ctx, *userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	used, err := q.CustomerUsage(ctx, customer.UserID)
	if err == nil && used.Databases >= customer.MaxDatabases {
		err = ErrDatabaseLimit
	}
	return err
}

// CustomerCertificates is how many a customer may request a day: the certificate authority limits the whole server.
const CustomerCertificates = 20

// ErrCertificateLimit is for a customer who requested all the certificates of a day.
var ErrCertificateLimit = errors.New("too many certificates were requested today")

// RoomForCertificate checks the limit of a customer in the transaction that adds the job. Others have none.
func RoomForCertificate(ctx context.Context, q *db.Queries, userID *int64) error {
	if userID == nil {
		return nil
	}
	if _, err := q.GetCustomer(ctx, *userID); errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	today, err := q.CountJobsOfUserSince(ctx, db.CountJobsOfUserSinceParams{UserID: userID, Kind: "certificate.issue", CreatedAt: time.Now().AddDate(0, 0, -1).Unix()})
	if err == nil && today >= CustomerCertificates {
		err = ErrCertificateLimit
	}
	return err
}

// roomOfCustomer returns the bytes that are left of the storage of the customer who has the site, and 0 if nothing limits it. Somebody at
// the limit gets 1, so that a restore over the files can still replace them.
func roomOfCustomer(ctx context.Context, q *db.Queries, siteID int64) (room int64, err error) {
	customers, err := q.CustomersOfSite(ctx, siteID)
	if err != nil {
		return 0, err
	}
	for _, c := range customers {
		if c.DiskMb == 0 {
			continue
		}
		used, err := q.CustomerUsage(ctx, c.UserID)
		if err != nil {
			return 0, err
		}
		left := max(c.DiskMb<<20-used.LiveBytes-used.BackupBytes, 1)
		if room == 0 || left < room {
			room = left
		}
	}
	return room, nil
}

// checkCustomerStorage measures the sites of customers with a limit more often than others: SFTP and the sites themselves
// can write past it, so an owner has to hear about it.
func checkCustomerStorage(ctx context.Context, d *Deps) error {
	rows, err := d.Store.LimitedCustomers(ctx)
	if err != nil {
		return err
	}
	over, rest := map[string]bool{}, "Until this changes, uploads and new sites are refused, but SFTP and the sites can still write."
	if features.Enabled(ctx, d.Store, quotaFeature) {
		rest = "Until this changes, uploads and new sites are refused, and the sites can't take more space."
	}
	for _, c := range rows {
		if err := measureCustomer(ctx, d, c.UserID); err != nil {
			return err
		}
		used, err := d.Store.CustomerUsage(ctx, c.UserID)
		if err != nil {
			return err
		}
		if used.LiveBytes+used.BackupBytes <= c.DiskMb<<20 {
			continue
		}
		id := strconv.FormatInt(c.UserID, 10)
		over[id] = true
		if err := RaiseAlert(ctx, d, Alert{
			Key: customerStorageAlert + id, Severity: "warning", Title: "Storage of customer " + c.Name + " is used up",
			Detail: fmt.Sprintf("%.1f of %.1f GB. "+rest,
				float64(used.LiveBytes+used.BackupBytes)/(1<<30), float64(c.DiskMb)/1024),
		}); err != nil {
			return err
		}
	}
	return errors.Join(clearStaleAlerts(ctx, d, customerStorageAlert, func(id string) bool { return over[id] }), syncQuotas(ctx, d))
}

func measureCustomer(ctx context.Context, d *Deps, userID int64) error {
	ids, err := d.Store.ListGrants(ctx, userID)
	if err != nil {
		return err
	}
	var sites []db.Site
	for _, id := range ids {
		site, err := d.Store.GetSite(ctx, id)
		if err != nil {
			return err
		}
		sites = append(sites, site)
	}
	if err := measureSites(ctx, d, sites...); err != nil {
		if ctx.Err() != nil {
			return err
		}
		d.Log.Warn("measure the sites of a customer", "user", userID, "error", err) // those that could be measured count
	}
	return nil
}
