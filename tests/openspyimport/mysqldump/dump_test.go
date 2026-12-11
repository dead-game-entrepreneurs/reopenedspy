package mysqldump_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/openspyimport/mysqldump"
)

func open(t *testing.T, text string) *mysqldump.Dump {
	t.Helper()
	d, err := mysqldump.OpenDump(bytes.NewReader([]byte(text)))
	require.NoError(t, err)
	return d
}

func rows(t *testing.T, d *mysqldump.Dump, table string) []mysqldump.Row {
	t.Helper()
	var out []mysqldump.Row
	require.NoError(t, d.Rows(table, func(r mysqldump.Row) error {
		out = append(out, r)
		return nil
	}))
	return out
}

const header = `-- MySQL dump 10.13  Distrib 8.0.36, for Linux (x86_64)
--
-- Host: localhost    Database: GameTracker
/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;
/*!50503 SET NAMES utf8mb4 */;
# a hash comment; with a semicolon
USE ` + "`GameTracker`" + `;
`

func TestCreateTableColumns(t *testing.T) {
	d := open(t, header+"DROP TABLE IF EXISTS `t`;\n"+
		"CREATE TABLE IF NOT EXISTS `GameTracker`.`t` (\n"+
		"  `id` int(11) NOT NULL AUTO_INCREMENT,\n"+
		"  `lat` decimal(10,0) DEFAULT NULL COMMENT 'a, (b)',\n"+
		"  plain varchar(31) DEFAULT 'x;y',\n"+
		"  `key` int,\n"+
		"  PRIMARY KEY (`id`),\n"+
		"  KEY `k` (`lat`,`plain`),\n"+
		"  CONSTRAINT `fk` FOREIGN KEY (`id`) REFERENCES `u` (`id`),\n"+
		"  foreign key fk_user(plain) references users(id)\n"+
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;\n")
	assert.Equal(t, []string{"id", "lat", "plain", "key"}, d.Columns("t"))
	assert.Equal(t, []string{"t"}, d.Tables())
	assert.Zero(t, d.Inserts("t"))
}

func TestExtendedInsertValues(t *testing.T) {
	d := open(t, header+"CREATE TABLE `v` (`a` int, `b` text, `c` blob, `d` bit(1));\n"+
		"/*!40000 ALTER TABLE `v` DISABLE KEYS */;\n"+
		"INSERT INTO `v` VALUES (1,'it''s \\'q\\' \\\\ \\n\\r\\t\\0\\Z \\\" \\% \\_ ;',0x00FF10,b'1'),"+
		"(-2,NULL,_binary 'a\\0b',b'0'),\n(3.5e2,'',X'cafe',0x01),(+4,\"dq\",_utf8mb4'text',NULL);\n"+
		"/*!40000 ALTER TABLE `v` ENABLE KEYS */;\n")
	got := rows(t, d, "v")
	require.Len(t, got, 4)
	assert.Equal(t, []string{"a", "b", "c", "d"}, got[0].Columns)
	assert.Equal(t, mysqldump.Value{Kind: mysqldump.Number, Data: []byte("1")}, got[0].Values[0])
	assert.Equal(t, "it's 'q' \\ \n\r\t\x00\x1a \" \\% \\_ ;", string(got[0].Values[1].Data))
	assert.Equal(t, mysqldump.String, got[0].Values[1].Kind)
	assert.Equal(t, mysqldump.Value{Kind: mysqldump.Binary, Data: []byte{0, 0xff, 0x10}}, got[0].Values[2])
	assert.Equal(t, mysqldump.Value{Kind: mysqldump.Binary, Data: []byte{1}}, got[0].Values[3])

	assert.Equal(t, "-2", string(got[1].Values[0].Data))
	assert.Equal(t, mysqldump.Null, got[1].Values[1].Kind)
	assert.Equal(t, mysqldump.Value{Kind: mysqldump.Binary, Data: []byte("a\x00b")}, got[1].Values[2])
	assert.Equal(t, []byte{0}, got[1].Values[3].Data)

	assert.Equal(t, "3.5e2", string(got[2].Values[0].Data))
	assert.Equal(t, mysqldump.Value{Kind: mysqldump.String, Data: []byte{}}, got[2].Values[1])
	assert.Equal(t, []byte{0xca, 0xfe}, got[2].Values[2].Data)

	assert.Equal(t, "+4", string(got[3].Values[0].Data))
	assert.Equal(t, "dq", string(got[3].Values[1].Data))
	assert.Equal(t, mysqldump.Value{Kind: mysqldump.String, Data: []byte("text")}, got[3].Values[2])
	assert.Equal(t, mysqldump.Null, got[3].Values[3].Kind)
}

func TestInsertColumnListsAndQualifiedNames(t *testing.T) {
	d := open(t, "use Peerchat;\n"+
		"CREATE TABLE Peerchat.chanprops (id int, channelmask text, `limit` int);\n"+
		"INSERT INTO `Peerchat`.`chanprops` (`limit`, `ID`) VALUES (5, 1), (6, 2);\n"+
		"INSERT IGNORE INTO chanprops VALUES (3, 'INSERT INTO x VALUES (1);', 7);\n"+
		"REPLACE INTO `other` (a) VALUES ('skip me');\n"+
		"INSERT INTO `Chanprops` VALUES (4, '#c', 8) ON DUPLICATE KEY UPDATE `limit` = 8;\n")
	assert.Equal(t, []string{"chanprops", "other"}, d.Tables())
	assert.Equal(t, 3, d.Inserts("chanprops"))
	got := rows(t, d, "chanprops")
	require.Len(t, got, 4)
	assert.Equal(t, []string{"limit", "id"}, got[0].Columns)
	assert.Equal(t, "2", string(got[1].Values[1].Data))
	assert.Equal(t, []string{"id", "channelmask", "limit"}, got[2].Columns)
	assert.Equal(t, "INSERT INTO x VALUES (1);", string(got[2].Values[1].Data))
	assert.Equal(t, "#c", string(got[3].Values[1].Data))
	assert.Equal(t, 6, got[3].Line)
}

func TestMalformedDumps(t *testing.T) {
	_, err := mysqldump.OpenDump(strings.NewReader("INSERT INTO t VALUES (1,'open);\n"))
	var syntax *mysqldump.SyntaxError
	require.ErrorAs(t, err, &syntax)
	assert.Equal(t, 1, syntax.Line)
	assert.NotContains(t, err.Error(), "open", "errors never quote dump text")

	_, err = mysqldump.OpenDump(strings.NewReader("/* never closed"))
	require.ErrorAs(t, err, &syntax)

	d := open(t, "CREATE TABLE t (a int, b int);\nINSERT INTO t VALUES (1,2),(3);\n")
	err = d.Rows("t", func(mysqldump.Row) error { return nil })
	require.ErrorContains(t, err, "1 values for 2 columns")

	d = open(t, "INSERT INTO t VALUES (1);\n")
	require.ErrorContains(t, d.Rows("t", func(mysqldump.Row) error { return nil }), "no CREATE TABLE")

	d = open(t, "CREATE TABLE t (a int);\nINSERT INTO t SELECT 1;\n")
	require.ErrorContains(t, d.Rows("t", func(mysqldump.Row) error { return nil }), "VALUES")
}
