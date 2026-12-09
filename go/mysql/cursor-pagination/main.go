package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

func main() {
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		dsn = "root:root@tcp(127.0.0.1:3306)/crm?parseTime=true&loc=UTC"
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("open mysql: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		log.Fatalf("ping mysql: %v", err)
	}

	var total int64
	start := time.Now()
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM crm_leads WHERE owner_id = ? AND status = ?", 10086, 2).Scan(&total); err != nil {
		log.Fatalf("count leads: %v", err)
	}
	fmt.Printf("COUNT(*) = %d (took %s)\n\n", total, time.Since(start).Round(time.Microsecond))

	p1, err := QueryLeads(ctx, db, 10086, 2, "", 5)
	if err != nil {
		log.Fatalf("page 1: %v", err)
	}
	printPage("Page 1", p1)

	p2, err := QueryLeads(ctx, db, 10086, 2, p1.NextCursor, 5)
	if err != nil {
		log.Fatalf("page 2: %v", err)
	}
	printPage("Page 2", p2)
}

func printPage(label string, p *PageResult) {
	fmt.Printf("=== %s (has_more=%v, next_cursor=%s) ===\n", label, p.HasMore, p.NextCursor)
	for _, item := range p.Items {
		fmt.Printf("  id=%d owner=%d status=%d name=%s updated_at=%s\n",
			item.ID, item.OwnerID, item.Status, item.CustomerName, item.UpdatedAt.Format(time.DateTime))
	}
	fmt.Println()
}
