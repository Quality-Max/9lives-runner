import json
import os
import sqlite3
import sys

with open(sys.argv[1]) as file, sqlite3.connect("/data/shop.db") as db:
    for shopper in json.load(file):
        db.execute("INSERT INTO shoppers VALUES (?, ?)", (shopper["name"], os.environ["SHOPPER_PASSWORD"]))
