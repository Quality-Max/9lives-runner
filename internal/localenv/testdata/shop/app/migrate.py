import sqlite3

with sqlite3.connect("/data/shop.db") as db:
    db.execute("CREATE TABLE shoppers (name TEXT PRIMARY KEY, password TEXT NOT NULL)")
