package tenantexit

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// readme writes README.txt for whoever receives the export: what is in it, how to open and read it, what is not in it, how
// to check it, and a list of its tables.
func readme(w io.Writer, m *Manifest) error {
	scope := "整个租户，公司：" + strings.Join(m.Companies, "、")
	if !m.Whole {
		scope = "仅公司 " + m.Companies[0] + "，不是整个租户"
	}
	state := map[string]string{"open": "使用中，导出之后数据仍会变化", Closing: "正在关闭，导出之后数据仍可能变化", Closed: "已关闭，数据不再变化"}[m.TenantState]
	filled := 0
	for _, t := range m.Tables {
		if t.Rows > 0 {
			filled++
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, bom+`租户 %s 的数据导出

导出时间：%s（北京时间 %s）
范围：%s
导出时租户的状态：%s

一、内容
  tables/        每张数据表一个 CSV 文件，共 %d 个，其中 %d 个有数据，见第六节的目录
  files/         文件与正式单据的原件，共 %d 个，字节与系统中保存的完全相同
  files/index.csv  每个原件的路径、SHA-256、所属对象（表和主键）、编号、原文件名
  schema.json    每张表的列、类型、主键、外键和中文说明
  manifest.json  清单：导出时间、数据库快照、每张表的行数和 SHA-256、数据库已执行的迁移
  SHA256SUMS     以上每个文件的 SHA-256

二、打开 CSV
  文件为 UTF-8 编码（带 BOM），逗号分隔，第一行是列名，用 Excel 或 WPS 双击可以正确显示中文。
  但双击打开时，表格软件会改掉长数字、前导零和日期，并可能执行以 = + - @ 开头的内容。正式使用请用
  “数据 > 从文本/CSV”导入，并把所有列设为“文本”；不要在原文件上保存。

三、读懂数据
  空单元格表示没有值；"" 表示值是空文本。
  时间一律是 UTC，例如 2026-12-22 06:30:00.123456+00 是北京时间 14:30。
  金额是整数，单位为币种的最小单位，列名以 _minor 结尾。小数位数在同一行以 minor_units 结尾的列；没有这一列时，
  看它所属的主表，或 brant_pol.config_revision 中 kind 为 currency 的币种配置。小数位数为 2 时，96000 就是 960.00。
  数量、单价、汇率等小数按原精度写出，没有舍入。
  花括号是列表，例如 {a,b}；花括号里有引号和冒号的是 JSON。
  tenant_id、company_id 是租户和公司；以 _id 结尾的列引用别的对象，schema.json 的 references 写明是哪张表。
  以 _by_kind、_by_id 结尾的两列是谁做的：human 是人员，ai 是 AI，system 是系统。
  row_version 是修改次数，_epoch 是当时的授权版本，_hash 和 _sha256 是校验值，日常使用可以忽略。
  存放文件的列里写的是该文件在本目录中的路径。

四、没有导出的内容
`, m.Tenant, m.ExportedAt.Format("2006-01-02 15:04:05 UTC"), m.ExportedAt.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05"),
		scope, state, len(m.Tables), filled, m.Documents.Count)
	var left []string
	for name, reason := range m.NotExported {
		left = append(left, "  "+name+"："+reason+"\n")
	}
	slices.Sort(left)
	out.WriteString(strings.Join(left, ""))
	fmt.Fprintf(&out, `  登录账号和密码由身份提供方保管，邮箱、银行等外部服务的密码不在数据库中，都不在本导出里。

五、核对
  Linux 或 macOS：在本目录执行 sha256sum -c SHA256SUMS（macOS 用 shasum -a 256 -c SHA256SUMS）。
  Windows：certutil -hashfile manifest.json SHA256，与交接单上的值比较；其他文件与 SHA256SUMS 中的值比较。
  manifest.json 的 SHA-256 代表整份导出，写在交接单上。
  本导出包含个人信息（姓名、电话、邮箱、往来邮件）和商业秘密，请加密保存，只给需要的人。

六、有数据的表
`)
	last := ""
	for _, t := range m.Tables {
		if t.Rows == 0 {
			continue
		}
		if schema, _, _ := strings.Cut(t.Table, "."); schema != last {
			name, _, _ := strings.Cut(words.Schemas[schema], "：")
			fmt.Fprintf(&out, "\n  %s %s\n", schema, name)
			last = schema
		}
		meaning, _, _ := strings.Cut(describe(t.Table), "：")
		out.WriteString(strings.TrimRight(fmt.Sprintf("    %s  %d 行  %s", t.File, t.Rows, meaning), " ") + "\n")
	}
	_, err := io.WriteString(w, out.String())
	return err
}
