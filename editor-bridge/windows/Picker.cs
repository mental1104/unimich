// Windows 自带 .NET Framework 4.x，安装无需更改 PowerShell 执行策略。
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Drawing;
using System.IO;
using System.Linq;
using System.Net;
using System.Text;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows.Forms;

partial class Picker : Form {
    static readonly string[] targets = { "resolve", "lightroom", "affinity" };
    static readonly string home = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
    static readonly JavaScriptSerializer json = new JavaScriptSerializer();
    static string Target(string uri) {
        return targets.SingleOrDefault(t => uri == "unimich://picker/" + t);
    }
    static DataObject Drop(string[] paths) {
        var data = new DataObject();
        data.SetData(DataFormats.FileDrop, paths);
        return data;
    }
    // 仅复用当前登录用户的持久映射。映射稍后建立时，下一次任务即可发现。
    static string HomeServer(IEnumerable<string> paths) {
        var servers = paths.Where(path => path != null &&
            System.Text.RegularExpressions.Regex.IsMatch(path, @"\A\\\\[a-zA-Z0-9.-]+\\home\z",
                System.Text.RegularExpressions.RegexOptions.IgnoreCase))
            .Select(path => path.Split('\\')[2]).Distinct(StringComparer.OrdinalIgnoreCase).ToArray();
        return servers.Length == 1 ? servers[0] : null;
    }
    static string SavedServer() {
            var paths = new List<string>();
            using (var network = Microsoft.Win32.Registry.CurrentUser.OpenSubKey("Network")) {
                if (network != null) foreach (var key in network.GetSubKeyNames()) {
                    using (var drive = network.OpenSubKey(key)) {
                        if (drive != null) paths.Add(drive.GetValue("RemotePath") as string);
                    }
                }
            }
            return HomeServer(paths);
    }
    static int Mount() {
        try {
            string server = SavedServer();
            var start = new ProcessStartInfo(Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "editor-bridge.exe"),
                "-resolve-mount" + (server == null ? "" : " " + server)) {
                UseShellExecute = false, CreateNoWindow = true
            };
            using (var process = Process.Start(start)) {
                process.WaitForExit();
                return process.ExitCode;
            }
        } catch { return 1; }
    }
    public class Health {
        public string Name {get;set;}
        public string State {get;set;}
        public string Detail {get;set;}
    }
    static Health[] ReadHealth(bool repair) {
        string server=SavedServer();
        var start=new ProcessStartInfo(Path.Combine(AppDomain.CurrentDomain.BaseDirectory,"editor-bridge.exe"),
            (repair ? "-repair-environment" : "-environment") + (server == null ? "" : " "+server)) {
            UseShellExecute=false, CreateNoWindow=true, RedirectStandardOutput=true, StandardOutputEncoding=Encoding.UTF8
        };
        using (var p=Process.Start(start)) {
            var data=p.StandardOutput.ReadToEnd();
            p.WaitForExit();
            if (p.ExitCode!=0) throw new InvalidDataException();
            return new JavaScriptSerializer().Deserialize<Health[]>(data);
        }
    }
    static Button EnvironmentButton() {
        var button=new Button { Text="剪辑环境", Width=110, Height=34 };
        button.Click+=delegate { ShowEnvironment(button.FindForm()); };
        return button;
    }
    static void ShowEnvironment(Form owner) {
        using (var pane=new Form { Text="Unimich · 剪辑环境", Font=new Font("Microsoft YaHei UI",10),
            BackColor=Color.White, ClientSize=new Size(680,545), StartPosition=FormStartPosition.CenterParent,
            FormBorderStyle=FormBorderStyle.FixedDialog, MaximizeBox=false, MinimizeBox=false }) {
            var summary=new Label { Font=new Font(pane.Font.FontFamily,13,FontStyle.Bold) };
            summary.SetBounds(22,18,640,34);
            var list=new TableLayoutPanel { ColumnCount=3, AutoScroll=true };
            list.SetBounds(20,62,640,370);
            list.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute,165));
            list.ColumnStyles.Add(new ColumnStyle(SizeType.Absolute,80));
            list.ColumnStyles.Add(new ColumnStyle(SizeType.Percent,100));
            var note=new Label { Text="自动修复会重试当前账号的共享连接，保留工程、路径设置和现有盘符。", ForeColor=Color.DimGray };
            note.SetBounds(22,448,640,30);
            var details=new Button { Text="查看诊断" };
            var retry=new Button { Text="重新检测" };
            var repair=new Button { Text="自动修复", BackColor=Color.Teal, ForeColor=Color.White, FlatStyle=FlatStyle.Flat };
            details.SetBounds(22,487,118,38);
            retry.SetBounds(410,487,118,38);
            repair.SetBounds(540,487,118,38);
            pane.Controls.AddRange(new Control[] { summary,list,note,details,retry,repair });
            Health[] rows=new Health[0];
            bool expanded=false;
            Action render=delegate {
                list.Visible=true;
                list.SuspendLayout();
                while(list.Controls.Count>0) list.Controls[0].Dispose();
                list.RowStyles.Clear();
                list.RowCount=rows.Length;
                for (int i=0;i<rows.Length;i++) {
                    var item=rows[i];
                    bool ok=item.State=="ok", skip=item.State=="skip";
                    list.RowStyles.Add(new RowStyle(SizeType.Absolute,expanded || !ok ? 54 : 42));
                    string[] cells={ item.Name,ok ? "通过" : skip ? "未核验" : "异常",expanded || !ok ? item.Detail : "" };
                    for (int col=0;col<3;col++) list.Controls.Add(new Label {
                        Text=cells[col],TextAlign=ContentAlignment.MiddleLeft,Dock=DockStyle.Fill,
                        ForeColor=col==0 ? Color.Black : col==2 || skip ? Color.DimGray : ok ? Color.Teal : Color.DarkOrange
                    },col,i);
                }
                list.ResumeLayout();
            };
            Func<bool,Task> refresh=async fix=>{
                details.Enabled=retry.Enabled=repair.Enabled=false;
                summary.Text=fix ? "正在重连共享并复检…" : "正在检测剪辑环境…";
                try {
                    rows=await Task.Run(()=>ReadHealth(fix));
                    if (pane.IsDisposed) return;
                    summary.Text=String.Format("剪辑环境    {0} 项异常  ·  {1} 项未核验    {2:HH:mm:ss}",
                        rows.Count(x=>x.State=="fail"),rows.Count(x=>x.State=="skip"),DateTime.Now);
                    render();
                } catch {
                    if (!pane.IsDisposed) { list.Visible=false; summary.Text="检测失败，请检查选片器安装目录"; }
                }
                if (!pane.IsDisposed) details.Enabled=retry.Enabled=repair.Enabled=true;
            };
            details.Click+=delegate { expanded=!expanded; details.Text=expanded ? "收起诊断" : "查看诊断"; render(); };
            retry.Click+=async delegate { await refresh(false); };
            repair.Click+=async delegate { await refresh(true); };
            pane.Shown+=async delegate { await refresh(false); };
            pane.ShowDialog(owner);
        }
    }
    [STAThread]
    static int Main(string[] args) {
        if (args.Length == 1 && args[0] == "--resolve-mount") return Mount();
        Application.EnableVisualStyles();
        try {
            if (args.Length > 1) return 2;
            if (args.Length == 0) return Login("resolve");
            if (args[0] == "--test") {
                if (HomeServer(new [] { @"\\nas\home", @"\\NAS\HOME", @"\\other\shared" }) != "nas" ||
                    HomeServer(new [] { @"\\nas\home", @"\\other\home" }) != null ||
                    HomeServer(new [] { @"\\nas\home\sub" }) != null) return 5;
                var paths = new [] { @"\\host\home\Originals\test.jpg", @"C:\Edits\sample.jpg" };
                if (!paths.SequenceEqual((string[])Drop(paths).GetData(DataFormats.FileDrop)) ||
                    targets.Any(t => Target("unimich://picker/" + t) != t) ||
                    Target("unimich://picker/resolve?file=x") != null ||
                    Target("unimich://other/resolve") != null) return 3;
                using (var form = new Picker("http://127.0.0.1:1/test/")) {
                    if (form.destination.Items.Count != 3) return 4;
                }
                return 0;
            }
            if (args[0] == "--session") {
                string url = Console.ReadLine();
                if (url == null || !System.Text.RegularExpressions.Regex.IsMatch(url,
                    @"\Ahttp://127\.0\.0\.1:[0-9]+/[A-Za-z0-9_-]+/\z")) return 2;
                var picker = new Picker(url);
#if TEST_PICKER
                picker.Shown += picker.CheckSession;
#endif
                Application.Run(picker);
                return 0;
            }
            var target = Target(args[0]);
            return target == null ? 2 : Login(target);
        } catch (Exception) {
            MessageBox.Show("无法启动，请检查 resolve.json 和安装目录。", "Unimich");
            return 1;
        }
    }
    static int Login(string target) {
        var config = json.Deserialize<Dictionary<string,object>>(File.ReadAllText(
            Path.Combine(home, ".config", "unimich", "resolve.json")));
        var origin = new Uri((string)config["Origin"]);
        if (origin.Scheme != "https" || origin.UserInfo != "" ||
            origin.GetLeftPart(UriPartial.Authority) != (string)config["Origin"]) return 2;
        using (var form = new Form { Text = "Unimich · " + target, ClientSize = new Size(480,145),
            StartPosition = FormStartPosition.CenterScreen, FormBorderStyle = FormBorderStyle.FixedDialog }) {
            var key = new TextBox { UseSystemPasswordChar = true, MaxLength = 4095 };
            var enter = new Button { Text = "进入选片器", DialogResult = DialogResult.OK };
            var label = new Label { Text = origin.Authority + "   ·   只读 API Key（仅本次使用）" };
            label.SetBounds(20,18,440,24);
            key.SetBounds(20,48,440,26);
            enter.SetBounds(320,90,140,34);
            form.Controls.AddRange(new Control[] { label, key, enter });
            var environment=EnvironmentButton();
            environment.Location=new Point(20,90);
            form.Controls.Add(environment);
            form.AcceptButton = enter;
            if (form.ShowDialog() != DialogResult.OK || key.Text.Trim() == "") return 0;
            var start = new ProcessStartInfo(Path.Combine(AppDomain.CurrentDomain.BaseDirectory,"editor-bridge.exe"),
                "-browse -server " + origin.GetLeftPart(UriPartial.Authority) + " -app " + target +
                " -dir \"" + Path.Combine(home, "Unimich Media") + "\"") {
                UseShellExecute = false, CreateNoWindow = true, RedirectStandardInput = true
            };
            using (var bridge = Process.Start(start)) {
                bridge.StandardInput.Write(key.Text.Trim());
                bridge.StandardInput.Close();
                key.Clear();
                bridge.WaitForExit();
                if (bridge.ExitCode != 0) MessageBox.Show("选片服务异常退出，请检查安装和配置。");
                return bridge.ExitCode;
            }
        }
    }

    public class Asset { public string ID {get;set;} public string OriginalFileName {get;set;} public bool Supported {get;set;} public bool IsOffline {get;set;} }
    public class Page { public Asset[] Items {get;set;} public string NextPage {get;set;} }
    public class Album { public string ID {get;set;} public string AlbumName {get;set;} public override string ToString() { return AlbumName; } }
    readonly string endpoint;
    readonly ComboBox destination = new ComboBox { Width=165, DropDownStyle=ComboBoxStyle.DropDownList };
    readonly ComboBox albums = new ComboBox { Width=210, DropDownStyle=ComboBoxStyle.DropDownList };
    readonly TextBox query = new TextBox { Width=200 };
    readonly Button search = new Button { Text="搜索" }, previous = new Button { Text="上一页" },
        next = new Button { Text="下一页" }, clear = new Button { Text="清空" },
        prepare = new Button { Text="准备素材", Width=120 }, drag = new Button { Text="拖到编辑器", Width=150 };
    readonly CheckBox raw = new CheckBox { Text="优先 RAW", Checked=true, Width=115 };
    readonly Label status = new Label { Dock=DockStyle.Bottom, Height=38, Padding=new Padding(12,6,0,0) };
    readonly ListView grid = new ListView { Dock=DockStyle.Fill, CheckBoxes=true, View=View.LargeIcon,
        HideSelection=false, BorderStyle=BorderStyle.None, ShowItemToolTips=true };
    readonly ImageList images = new ImageList { ImageSize=new Size(164,114), ColorDepth=ColorDepth.Depth32Bit };
    readonly List<string> ids = new List<string>();
    string Editor { get { return targets[destination.SelectedIndex]; } }
    int number=1, more;
    bool busy;
    public Picker(string url) {
        endpoint=url;
        Text="Unimich   /   素材中心";
        Font=new Font("Microsoft YaHei UI", 10);
        BackColor=Color.WhiteSmoke;
        ClientSize=new Size(1100,730);
        MinimumSize=new Size(980,540);
        StartPosition=FormStartPosition.CenterScreen;
        var top=new FlowLayoutPanel { Dock=DockStyle.Top, Height=58, Padding=new Padding(10) };
        var bottom=new FlowLayoutPanel { Dock=DockStyle.Bottom, Height=55, Padding=new Padding(10,6,0,0) };
        destination.Items.AddRange(new [] { "DaVinci Resolve", "Lightroom Classic", "Affinity" });
        albums.Items.Add(new Album { AlbumName="全部素材" });
        albums.SelectedIndex=0;
        top.Controls.AddRange(new Control[] { destination, albums, query, search, raw });
        bottom.Controls.AddRange(new Control[] { previous, next, clear, prepare, drag, EnvironmentButton() });
        foreach (var b in new [] {search,previous,next,clear,prepare,drag}) b.Height=34;
        grid.LargeImageList=images;
        Controls.AddRange(new Control[] { grid, top, bottom, status });
        AcceptButton=search;
        drag.Enabled=false;
        Shown += async delegate {
            await Run(async delegate {
                int index=Array.IndexOf(targets,Encoding.UTF8.GetString(await Request("target",null)));
                if (index<0) throw new InvalidDataException();
                destination.SelectedIndex=index;
                await LoadPage(1);
                try {
                    foreach (var album in await Read<Album[]>("albums",null) ?? new Album[0]) albums.Items.Add(album);
                } catch { status.Text+="   ·   相簿不可用，请检查 album.read"; }
            });
        };
        destination.SelectedIndexChanged += async delegate {
            raw.Visible=Editor=="lightroom";
            ids.Clear();
            InvalidateDrop();
            if (!busy) await Run(() => LoadPage(1));
        };
        search.Click += async delegate { await Run(() => LoadPage(1)); };
        albums.SelectedIndexChanged += async delegate { if (!busy) await Run(() => LoadPage(1)); };
        previous.Click += async delegate { await Run(() => LoadPage(number-1)); };
        next.Click += async delegate { await Run(() => LoadPage(more)); };
        query.TextChanged += delegate { previous.Enabled=next.Enabled=false; };
        raw.CheckedChanged += delegate { InvalidateDrop(); };
        grid.ItemChecked += delegate(object sender, ItemCheckedEventArgs e) {
            if (busy) return;
            var id=(string)e.Item.Tag;
            if (e.Item.Checked) ids.Add(id); else ids.Remove(id);
            InvalidateDrop();
        };
        clear.Click += delegate {
            foreach(ListViewItem item in grid.Items) item.Checked=false;
            ids.Clear();
            InvalidateDrop();
        };
        prepare.Click += async delegate { await Run(Prepare); };
        drag.MouseDown += delegate(object sender, MouseEventArgs e) {
            if (e.Button==MouseButtons.Left && drag.Tag!=null) drag.DoDragDrop(drag.Tag,DragDropEffects.Copy);
        };
        FormClosed += delegate { images.Dispose(); };
        Enabled=false;
    }
    void InvalidateDrop() {
        drag.Tag=null;
        drag.Enabled=false;
        prepare.Enabled=ids.Count>0 && ids.Count<=500;
        status.Text=String.Format("第 {0} 页   ·   已选 {1} / 500   ·   勾选可跨页保留，切换编辑器会清空选择",number,ids.Count);
    }
    async Task Run(Func<Task> work) {
        if (busy) return;
        busy=true;
        Enabled=false;
        UseWaitCursor=true;
        status.Text="正在读取…";
        try { await work(); }
        catch (Exception) { status.Text="读取失败，请核对图库权限、NAS 登录及网络连接。"; }
        finally { busy=false; Enabled=true; UseWaitCursor=false; }
    }
    async Task<byte[]> Request(string route, object data) {
        using (var client=new WebClient { Proxy=null }) {
            var url=new Uri(endpoint+route);
            if (data==null) return await client.DownloadDataTaskAsync(url);
            client.Headers["Origin"]=url.GetLeftPart(UriPartial.Authority);
            client.Headers["Content-Type"]="application/json";
            client.Headers["X-Unimich-Target"]=Editor;
            if (Editor=="lightroom" && raw.Checked) client.Headers["X-Unimich-Prefer-RAW"]="1";
            return await client.UploadDataTaskAsync(url,"POST",Encoding.UTF8.GetBytes(json.Serialize(data)));
        }
    }
    async Task<T> Read<T>(string route,object data) {
        return json.Deserialize<T>(Encoding.UTF8.GetString(await Request(route,data)));
    }
    async Task LoadPage(int page) {
        grid.Items.Clear();
        images.Images.Clear();
        previous.Enabled=next.Enabled=false;
        var result=await Read<Page>("search",new { Query=query.Text, Album=((Album)albums.SelectedItem).ID, Page=page });
        number=page;
        var items=(result.Items ?? new Asset[0]).Where(i => i.Supported && !i.IsOffline).ToArray();
        for (int i=0; i<items.Length; i+=6) {
            await Task.WhenAll(items.Skip(i).Take(6).Select(AddThumbnail));
        }
        previous.Enabled=number>1;
        next.Enabled=int.TryParse(result.NextPage,out more) && more>number;
        InvalidateDrop();
        if (items.Length==0) status.Text+="   ·   本页没有可用素材";
    }
    async Task AddThumbnail(Asset a) {
        var row=new ListViewItem(a.OriginalFileName) { Tag=a.ID, ToolTipText=a.OriginalFileName, Checked=ids.Contains(a.ID) };
        grid.Items.Add(row);
        try {
            using (var stream=new MemoryStream(await Request("thumb/"+a.ID,null)))
            using (var img=Image.FromStream(stream))
            using (var tile=new Bitmap(164,114))
            using (var g=Graphics.FromImage(tile)) {
                float k=Math.Min(164f/img.Width,114f/img.Height);
                g.DrawImage(img,(164-img.Width*k)/2,(114-img.Height*k)/2,img.Width*k,img.Height*k);
                row.ImageIndex=images.Images.Add(tile,Color.Transparent);
            }
        } catch { row.ToolTipText+=" · 无预览"; }
    }
    async Task Prepare() {
        drag.Enabled=false;
        var paths=await Read<string[]>("prepare",ids.ToArray());
        if (paths==null || paths.Length==0 || paths.Length>ids.Count ||
            (Editor!="lightroom" && paths.Length!=ids.Count)) throw new InvalidDataException();
        drag.Tag=Drop(paths);
        drag.Enabled=true;
        status.Text=String.Format("已准备 {0} 项{1}，将「拖到编辑器」拖入 {2}。",paths.Length,
            Editor=="affinity" ? "本地编辑副本" : "只读 NAS 原片",destination.Text);
    }
}
