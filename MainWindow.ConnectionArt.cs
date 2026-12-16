using System.Drawing.Drawing2D;
using static LinkDesk.UiText;

namespace LinkDesk;

internal sealed partial class MainWindow
{
    // Painter uses logical coordinates so the fold lines remain crisp at any DPI.
    private sealed class ConnectionArt : RoundedPanel
    {
        public ConnectionArt() : base(16) { ResizeRedraw = true; BackColor = Tint; }

        protected override void OnPaintBackground(PaintEventArgs e)
        {
            if (Width < 1 || Height < 1) return;
            var g = e.Graphics;
            using var fill = new LinearGradientBrush(ClientRectangle,
                Color.FromArgb(255, 241, 226), Color.FromArgb(255, 207, 168), 12f);
            g.FillRectangle(fill, ClientRectangle);
            var state = g.Save();
            g.SmoothingMode = SmoothingMode.AntiAlias;
            var scale = Math.Min(Height / 168f, Width / 490f);
            g.TranslateTransform(Width - 105 * scale, Height / 2f);
            g.ScaleTransform(scale, scale);
            using var line = new Pen(Color.FromArgb(146, 255, 255, 255), 1.15f);
            for (var r = 71; r <= 173; r += 34) g.DrawEllipse(line, -r, -r, 2*r, 2*r);
            g.FillEllipse(Brushes.White, -94, -53, 7, 7);
            g.FillEllipse(Brushes.White, 48, 46, 6, 6);
            g.FillEllipse(Brushes.White, -134, 44, 4, 4);
            // Folded kite from the four facets of LinkDesk's desktop mark.
            void Fold(int rgb, params Point[] vertices)
            {
                using var brush = new SolidBrush(Color.FromArgb(255, Color.FromArgb(rgb)));
                g.FillPolygon(brush, vertices);
            }
            Fold(0xffb33d, new(-65, 1), new(3,-13), new(-14, 33));
            Fold(0xff7621, new(-10,-64), new(54,3), new(0,-6));
            Fold(0xf69122, new(0,-6), new(54,3), new(15,29));
            Fold(0xc34212, new(0,-6), new(15,29), new(3,62), new(-14,33));
            Fold(0xe95912, new(-10,-64), new(0,-6), new(-14,33));
            g.Restore(state);
        }
    }

    private sealed class InvitationTile : Button
    {
        private readonly bool qr;
        private readonly string subtitle;
        private bool hover;
        private bool pressed;
        public InvitationTile(bool qr, string label, string subtitle, Action action)
        {
            this.qr = qr;
            this.subtitle = subtitle;
            Text = AccessibleName = label;
            AccessibleDescription = subtitle;
            Dock = DockStyle.Fill;
            Margin = qr ? new Padding(0, 0, 6, 0) : new Padding(6, 0, 0, 0);
            Cursor = Cursors.Hand;
            FlatStyle = FlatStyle.Flat;
            FlatAppearance.BorderSize = 0;
            BackColor = Canvas;
            DoubleBuffered = ResizeRedraw = true;
            Click += (_, _) => action();
            MouseEnter += (_, _) => { hover = true; Invalidate(); };
            MouseLeave += (_, _) => { hover = pressed = false; Invalidate(); };
            MouseDown += (_, _) => { pressed = true; Invalidate(); };
            MouseUp += (_, _) => { pressed = false; Invalidate(); };
        }

        protected override void OnPaint(PaintEventArgs e)
        {
            if (Width < 2 || Height < 2) return;
            var g = e.Graphics;
            g.Clear(Canvas);
            g.SmoothingMode = SmoothingMode.AntiAlias;
            int D(int value) => LogicalToDeviceUnits(value);
            using var shape = RoundedPath(Rectangle.Inflate(ClientRectangle, -D(1), -D(1)), D(16), CornerEdges.All);
            using var background = new SolidBrush(pressed ? RailSelected : hover ? Tint : Color.White);
            using var edge = new Pen(hover || (Focused && ShowFocusCues) ? Accent : Stroke, D(1));
            g.FillPath(background, shape);
            g.DrawPath(edge, shape);
            var state = g.Save();
            g.TranslateTransform(D(18), Height / 2f - D(20));
            g.ScaleTransform(DeviceDpi / 96f, DeviceDpi / 96f);
            using var tile = RoundedPath(new Rectangle(0,0,40,40), 11, CornerEdges.All);
            using var soft = new SolidBrush(Tint);
            using var ink = new Pen(Accent, 2) { LineJoin = LineJoin.Round };
            g.FillPath(soft, tile);
            if (qr)
            {
                g.DrawRectangle(ink,10,10,7,7);
                g.DrawRectangle(ink,23,10,7,7);
                g.DrawRectangle(ink,10,23,7,7);
                g.DrawLines(ink, new Point[] { new(22,26), new(22,22), new(26,22) });
                g.DrawLines(ink, new Point[] { new(26,30), new(30,30), new(30,24) });
            }
            else
            {
                g.DrawRectangle(ink,15,15,14,16);
                g.DrawLines(ink, new Point[] { new(12,25), new(10,25), new(10,10), new(24,10), new(24,12) });
            }
            g.Restore(state);
            using var title = new Font(Font, FontStyle.Bold);
            using var hint = new Font(Font.FontFamily, 9f);
            var flags = TextFormatFlags.SingleLine | TextFormatFlags.VerticalCenter | TextFormatFlags.NoPrefix | TextFormatFlags.EndEllipsis;
            var area = new Rectangle(D(68), Height/2-D(24), Math.Max(0, Width-D(76)), D(24));
            TextRenderer.DrawText(g, Text, title, area, Ink, flags);
            area.Y += D(23);
            TextRenderer.DrawText(g, subtitle, hint, area, Muted, flags);
        }
    }
}
