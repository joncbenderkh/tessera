# tessera

A desktop dashboard: a window of panels, each drawn from a plugin's views, laid out by one YAML config file.

## Language

**Change**:
One alteration of the config that the host makes: a move, a resize, an enable, a new layout or new settings from the window, or the theme from the header. Those from the window are applied to the shown config at once and saved to the file in the background; the theme is shown by the window and only saved.
_Avoid_: mutation; "layout change" for one that alters settings

**Edit**:
Making a **Change** to a config: it works on a copy, refuses a **Change** that fails or leaves the config invalid, and says whether anything changed. The window, reload replay, the save, and edit mode's preview all make each **Change** through an Edit.
Not to be confused with edit mode, the window's mode for moving and resizing panels, whose changes are among those made through an Edit.
_Avoid_: apply, update (the save to the file)
