"""Silent, time-limited foreground target. Only counts test events in its own window."""
import tkinter as tk
import time
import sys


def main():
    app = tk.Tk()
    app.title('LinkDesk input test')
    app.attributes('-fullscreen', True)
    app.attributes('-topmost', True)
    app.configure(bg='#162439')
    label = tk.Label(app, text='LinkDesk   /   Tab   Space   Wheel', font=('Segoe UI', 32),
                     bg='#162439', fg='#ffffff')
    label.place(relx=.5, rely=.5, anchor='center')
    start = time.monotonic()

    def record(kind):
        print(round((time.monotonic()-start)*1000), kind, flush=True)
        label.config(text=kind)
        return 'break'

    for key in ('space', 'Tab', 'Shift_L', 'ISO_Left_Tab'):
        for edge in ('Press', 'Release'):
            app.bind(f'<Key{edge}-{key}>', lambda _, k=key, e=edge: record(k+' '+e))
    app.bind('<MouseWheel>', lambda e: record('Wheel '+str(e.delta)))
    app.bind('<ButtonPress>', lambda e: record('Button down '+str(e.num)))
    app.bind('<ButtonRelease>', lambda e: record('Button up '+str(e.num)))
    app.bind('<Escape>', lambda _: app.destroy())
    app.bind('<FocusOut>', lambda _: record('blur'))
    app.after(350, app.focus_force)
    app.after(600, lambda: record('ready') if app.focus_get() else app.destroy())
    app.after(1000*min(int(sys.argv[1]) if len(sys.argv)>1 else 30, 90), app.destroy)
    app.mainloop()


if __name__ == '__main__':
    main()
