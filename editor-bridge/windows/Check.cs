// 仅在测试构建中连接本地测试夹具，不访问真实图库。
using System;
using System.Threading.Tasks;
using System.Windows.Forms;

partial class Picker {
    async void CheckSession(object sender, EventArgs e) {
        try {
            for(int i=0;busy && i<100;i++) await Task.Delay(50);
            if (busy || grid.Items.Count!=1 || albums.Items.Count!=2 || !next.Enabled) Environment.Exit(11);
            grid.Items[0].Checked=true;
            if (!prepare.Enabled || ids.Count!=1) Environment.Exit(12);
            await Run(() => LoadPage(2));
            if (!previous.Enabled || !grid.Items[0].Checked || ids.Count!=1) Environment.Exit(13);
            await Run(Prepare);
            if (!drag.Enabled || !((DataObject)drag.Tag).GetDataPresent(DataFormats.FileDrop)) Environment.Exit(14);
            destination.SelectedIndex=1;
            if (ids.Count!=0 || drag.Enabled) Environment.Exit(15);
            Close();
        } catch { Environment.Exit(16); }
    }
}
