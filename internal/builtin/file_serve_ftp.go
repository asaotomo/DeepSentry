package builtin

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"path"
	"strconv"
	"strings"
	"time"
)

func (s *fileServeSession) serveFTP(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go s.handleFTP(conn)
	}
}

type ftpConn struct {
	sess   *fileServeSession
	conn   net.Conn
	r      *bufio.Reader
	cwd    string
	authed bool
	userOK bool
	rest   int64
	pasv   net.Listener
}

func (s *fileServeSession) handleFTP(conn net.Conn) {
	if !s.trackFTPResource(conn) {
		return
	}
	defer s.releaseFTPResource(conn)
	fc := &ftpConn{sess: s, conn: conn, r: bufio.NewReader(conn), rest: 0}
	defer func() {
		if fc.pasv != nil {
			s.releaseFTPResource(fc.pasv)
		}
	}()
	fc.write(220, "DeepSentry FTP ready")
	for {
		select {
		case <-s.done:
			return
		default:
		}
		_ = conn.SetDeadline(time.Now().Add(5 * time.Minute))
		line, err := fc.r.ReadString('\n')
		if err != nil {
			return
		}
		select {
		case <-s.done:
			return
		default:
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		cmd, arg, _ := strings.Cut(line, " ")
		cmd = strings.ToUpper(strings.TrimSpace(cmd))
		arg = strings.TrimSpace(arg)
		if !fc.authed && cmd != "USER" && cmd != "PASS" && cmd != "QUIT" && cmd != "FEAT" && cmd != "SYST" && cmd != "NOOP" {
			fc.write(530, "请先登录")
			continue
		}
		switch cmd {
		case "USER":
			fc.userOK = subtleString(arg, s.user)
			fc.authed = false
			fc.write(331, "请输入口令")
		case "PASS":
			if fc.userOK && s.passwordOK(arg) {
				fc.authed = true
				fc.write(230, "登录成功")
			} else {
				fc.authed = false
				fc.userOK = false
				fc.write(530, "登录失败")
			}
		case "QUIT":
			fc.write(221, "再见")
			return
		case "NOOP":
			fc.write(200, "OK")
		case "SYST":
			fc.write(215, "UNIX Type: L8")
		case "FEAT":
			fc.writeRaw("211-Features:\r\n UTF8\r\n SIZE\r\n REST STREAM\r\n211 End\r\n")
		case "OPTS":
			fc.write(200, "UTF8 ON")
		case "TYPE", "MODE", "STRU":
			fc.write(200, "OK")
		case "PWD":
			fc.write(257, `"`+fc.displayCWD()+`" 当前目录`)
		case "CWD":
			fc.cwdCmd(arg)
		case "CDUP":
			fc.cwdCmd("..")
		case "PASV":
			fc.pasvCmd(false)
		case "EPSV":
			fc.pasvCmd(true)
		case "PORT", "EPRT":
			fc.write(502, "只支持被动模式")
		case "LIST", "NLST":
			fc.listCmd(arg, cmd == "NLST")
		case "SIZE":
			fc.sizeCmd(arg)
		case "REST":
			n, err := strconv.ParseInt(arg, 10, 64)
			if err != nil || n < 0 {
				fc.write(501, "REST 偏移无效")
				break
			}
			fc.rest = n
			fc.write(350, "从该偏移继续")
		case "RETR":
			fc.retrCmd(arg)
		case "STOR", "APPE":
			fc.storCmd(arg, cmd == "APPE")
		case "MKD":
			fc.mkdCmd(arg)
		case "DELE", "RMD", "RNFR", "RNTO", "SITE":
			fc.write(502, "文件服务不提供删除或改名")
		default:
			fc.write(502, "不支持的命令")
		}
	}
}

func (s *fileServeSession) passwordOK(pass string) bool {
	return s.authOK(s.user, pass)
}

func (fc *ftpConn) write(code int, text string) {
	fc.writeRaw(fmt.Sprintf("%d %s\r\n", code, text))
}

func (fc *ftpConn) writeRaw(text string) {
	_, _ = io.WriteString(fc.conn, text)
}

func (fc *ftpConn) displayCWD() string {
	if fc.cwd == "" {
		return "/"
	}
	return "/" + fc.cwd
}

func (fc *ftpConn) resolve(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return fc.cwd, nil
	}
	if strings.HasPrefix(name, "/") {
		return cleanServeRel(name)
	}
	return cleanServeRel(path.Join(fc.cwd, name))
}

func (fc *ftpConn) cwdCmd(name string) {
	rel, err := fc.resolve(name)
	if err != nil {
		fc.write(550, err.Error())
		return
	}
	info, err := fc.sess.fs.Stat(rel)
	if err != nil || !info.IsDir {
		fc.write(550, "目录不存在")
		return
	}
	fc.cwd = rel
	fc.write(250, "目录已切换")
}

func (fc *ftpConn) pasvCmd(epsv bool) {
	if fc.pasv != nil {
		fc.sess.releaseFTPResource(fc.pasv)
		fc.pasv = nil
	}
	host := "127.0.0.1"
	if fc.sess.ftpLn != nil {
		if h, _, err := net.SplitHostPort(fc.sess.ftpLn.Addr().String()); err == nil && h != "" {
			host = h
		}
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		fc.write(425, "打不开数据端口")
		return
	}
	if !fc.sess.trackFTPResource(ln) {
		return
	}
	fc.pasv = ln
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		fc.write(425, "数据端口无效")
		return
	}
	if epsv {
		fc.write(229, fmt.Sprintf("Entering Extended Passive Mode (|||%d|)", tcp.Port))
		return
	}
	ip := net.ParseIP(host).To4()
	if ip == nil {
		fc.write(522, "这个地址请使用 EPSV")
		return
	}
	p := tcp.Port
	fc.write(227, fmt.Sprintf("Entering Passive Mode (%d,%d,%d,%d,%d,%d)", ip[0], ip[1], ip[2], ip[3], p>>8, p&0xff))
}

func (fc *ftpConn) acceptData() (net.Conn, error) {
	if fc.pasv == nil {
		return nil, fmt.Errorf("请先 PASV")
	}
	if tcp, ok := fc.pasv.(*net.TCPListener); ok {
		_ = tcp.SetDeadline(time.Now().Add(30 * time.Second))
	}
	conn, err := fc.pasv.Accept()
	fc.sess.releaseFTPResource(fc.pasv)
	fc.pasv = nil
	if err == nil && !fc.sess.trackFTPResource(conn) {
		return nil, net.ErrClosed
	}
	return conn, err
}

func (fc *ftpConn) listCmd(arg string, namesOnly bool) {
	rel, err := fc.resolve(arg)
	if err != nil {
		fc.write(550, err.Error())
		return
	}
	info, err := fc.sess.fs.Stat(rel)
	if err != nil {
		fc.write(550, "路径不存在")
		return
	}
	var entries []serveEntry
	if info.IsDir {
		entries, err = fc.sess.fs.List(rel)
		if err != nil {
			fc.write(550, err.Error())
			return
		}
	} else {
		entries = []serveEntry{info}
	}
	fc.write(150, "开始传输目录")
	data, err := fc.acceptData()
	if err != nil {
		fc.write(425, "数据连接失败")
		return
	}
	defer fc.sess.releaseFTPResource(data)
	var b strings.Builder
	for _, entry := range entries {
		if entry.Name == "" || entry.Name == "." || entry.Name == ".." {
			continue
		}
		if namesOnly {
			b.WriteString(entry.Name + "\r\n")
			continue
		}
		kind := "-"
		if entry.IsDir {
			kind = "d"
		}
		b.WriteString(fmt.Sprintf("%sr--r--r-- 1 deepsentry deepsentry %d %s %s\r\n", kind, entry.Size, entry.Mod.Format("Jan _2 15:04"), entry.Name))
	}
	_, _ = io.WriteString(data, b.String())
	fc.write(226, "目录传输完成")
}

func (fc *ftpConn) sizeCmd(name string) {
	rel, err := fc.resolve(name)
	if err != nil {
		fc.write(550, err.Error())
		return
	}
	info, err := fc.sess.fs.Stat(rel)
	if err != nil || info.IsDir {
		fc.write(550, "文件不存在")
		return
	}
	fc.write(213, strconv.FormatInt(info.Size, 10))
}

func (fc *ftpConn) retrCmd(name string) {
	rel, err := fc.resolve(name)
	if err != nil || rel == "" {
		fc.write(550, "文件不存在")
		return
	}
	info, err := fc.sess.fs.Stat(rel)
	if err != nil || info.IsDir {
		fc.write(550, "文件不存在")
		return
	}
	offset := fc.rest
	fc.rest = 0
	if offset > info.Size {
		fc.write(554, "REST 超出文件长度")
		return
	}
	fc.write(150, "开始下载")
	data, err := fc.acceptData()
	if err != nil {
		fc.write(425, "数据连接失败")
		return
	}
	defer fc.sess.releaseFTPResource(data)
	if info.Size > offset {
		if err := copyServeRange(data, fc.sess.fs, rel, offset, info.Size-1); err != nil {
			fc.write(426, "下载中断")
			return
		}
	}
	fc.write(226, "下载完成")
}

func (fc *ftpConn) storCmd(name string, appendOnly bool) {
	if fc.sess.readOnly {
		fc.write(550, "服务是只读的")
		return
	}
	rel, err := fc.resolve(name)
	if err != nil || rel == "" {
		fc.write(550, "路径无效")
		return
	}
	offset := fc.rest
	fc.rest = 0
	if appendOnly {
		if info, err := fc.sess.fs.Stat(rel); err == nil && !info.IsDir {
			offset = info.Size
		} else {
			offset = 0
		}
	}
	fc.write(150, "开始上传")
	data, err := fc.acceptData()
	if err != nil {
		fc.write(425, "数据连接失败")
		return
	}
	defer fc.sess.releaseFTPResource(data)
	buf := make([]byte, 32*1024)
	first := true
	for {
		n, rerr := data.Read(buf)
		if n > 0 {
			truncate := first && offset == 0 && !appendOnly
			if _, werr := fc.sess.fs.WriteAt(rel, buf[:n], offset, truncate); werr != nil {
				fc.write(426, "写入失败")
				return
			}
			offset += int64(n)
			first = false
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			fc.write(426, "上传中断")
			return
		}
	}
	if first && offset == 0 {
		_, _ = fc.sess.fs.WriteAt(rel, nil, 0, true)
	}
	fc.write(226, "上传完成")
}

func (fc *ftpConn) mkdCmd(name string) {
	if fc.sess.readOnly {
		fc.write(550, "服务是只读的")
		return
	}
	rel, err := fc.resolve(name)
	if err != nil || rel == "" {
		fc.write(550, "路径无效")
		return
	}
	if err := fc.sess.fs.Mkdir(rel); err != nil {
		fc.write(550, err.Error())
		return
	}
	fc.write(257, `"`+rel+`" 目录已创建`)
}
