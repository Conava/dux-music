.pragma library

// Semantic colors are shared across every theme; a theme only carries the Material tonal palette.
const SEMANTIC_DARK = {
    error: "#F2B8B5",
    errorContainer: "#8C1D18",
    errorContainerText: "#F9DEDC",
    warning: "#FF9800",
    info: "#2196F3",
    success: "#4CAF50"
};

const SEMANTIC_LIGHT = {
    error: "#B3261E",
    errorContainer: "#F9DEDC",
    errorContainerText: "#410E0B",
    warning: "#E58A00",
    info: "#1565C0",
    success: "#2E7D32"
};

// The color presets before named themes; a saved one becomes Dux.
const RETIRED_PRESETS = ["purple", "blue", "green", "orange", "red", "cyan", "pink", "amber", "coral", "monochrome"];

const THEME_ORDER = ["dux", "catppuccin", "gruvbox", "nord", "tokyonight", "dracula", "rosepine", "everforest", "solarized", "onedark", "kanagawa"];

// Each theme maps its published palette onto the roles below, once per mode: the color mode picks the variant
// (the light one in light mode, the darkest dark one in dark mode). A value that missed WCAG AA (4.5:1) for its
// text pair is nudged just enough and says so. strip is the swatch card's row of key colors.
const THEMES = {
    // https://github.com/duxlabs-dev/dux-shell (the stock Material purple)
    dux: {
        name: "Dux",
        dark: {
            variant: "",
            strip: ["#D0BCFF", "#CCC2DC", "#EADDFF", "#4F378B", "#7D5260"],
            colors: {
                primary: "#D0BCFF",
                primaryText: "#381E72",
                primaryContainer: "#4F378B",
                secondary: "#CCC2DC",
                surface: "#141218",
                surfaceText: "#e6e0e9",
                surfaceVariant: "#49454e",
                surfaceVariantText: "#cac4cf",
                surfaceTint: "#D0BCFF",
                background: "#141218",
                backgroundText: "#e6e0e9",
                outline: "#948f99",
                surfaceContainer: "#211f24",
                surfaceContainerHigh: "#2b292f",
                surfaceContainerHighest: "#36343a"
            }
        },
        light: {
            variant: "",
            strip: ["#6750A4", "#625B71", "#EADDFF", "#7D5260", "#21005D"],
            colors: {
                primary: "#6750A4",
                primaryText: "#FFFFFF",
                primaryContainer: "#EADDFF",
                secondary: "#625B71",
                surface: "#FEF7FF",
                surfaceText: "#1D1B20",
                surfaceVariant: "#E7E0EC",
                surfaceVariantText: "#49454F",
                surfaceTint: "#6750A4",
                background: "#FEF7FF",
                backgroundText: "#1D1B20",
                outline: "#79747E",
                surfaceContainer: "#F3EDF7",
                surfaceContainerHigh: "#ECE6F0",
                surfaceContainerHighest: "#E6E0E9"
            }
        }
    },
    // https://catppuccin.com/palette
    catppuccin: {
        name: "Catppuccin",
        dark: {
            variant: "Mocha",
            strip: ["#cba6f7", "#f5c2e7", "#fab387", "#a6e3a1", "#89b4fa"],
            colors: {
                primary: "#cba6f7", // mauve
                primaryText: "#11111b", // crust
                primaryContainer: "#554a6e", // mauve 32% on base
                secondary: "#b4befe", // lavender
                surface: "#181825", // mantle
                surfaceText: "#cdd6f4", // text
                surfaceVariant: "#45475a", // surface1
                surfaceVariantText: "#bac2de", // subtext1
                surfaceTint: "#cba6f7", // mauve
                background: "#11111b", // crust
                backgroundText: "#cdd6f4", // text
                outline: "#7f849c", // overlay1
                surfaceContainer: "#1e1e2e", // base
                surfaceContainerHigh: "#313244", // surface0
                surfaceContainerHighest: "#45475a" // surface1
            }
        },
        light: {
            variant: "Latte",
            strip: ["#8839ef", "#ea76cb", "#fe640b", "#40a02b", "#1e66f5"],
            colors: {
                primary: "#8839ef", // mauve
                primaryText: "#ffffff", // white
                primaryContainer: "#dcd0f4", // mauve 18% on base
                secondary: "#7287fd", // lavender
                surface: "#eff1f5", // base
                surfaceText: "#4c4f69", // text
                surfaceVariant: "#ccd0da", // surface0
                surfaceVariantText: "#5c5f77", // subtext1
                surfaceTint: "#8839ef", // mauve
                background: "#eff1f5", // base
                backgroundText: "#4c4f69", // text
                outline: "#8c8fa1", // overlay1
                surfaceContainer: "#e6e9ef", // mantle
                surfaceContainerHigh: "#dce0e8", // crust
                surfaceContainerHighest: "#ccd0da" // surface0
            }
        }
    },
    // https://github.com/morhetz/gruvbox
    gruvbox: {
        name: "Gruvbox",
        dark: {
            variant: "",
            strip: ["#fe8019", "#fabd2f", "#b8bb26", "#8ec07c", "#fb4934"],
            colors: {
                primary: "#fe8019", // bright orange
                primaryText: "#1d2021", // bg0_h
                primaryContainer: "#684224", // orange 30% on bg0
                secondary: "#fabd2f", // bright yellow
                surface: "#1d2021", // bg0_h
                surfaceText: "#ebdbb2", // fg1
                surfaceVariant: "#504945", // bg2
                surfaceVariantText: "#d5c4a1", // fg2
                surfaceTint: "#fe8019", // bright orange
                background: "#1d2021", // bg0_h
                backgroundText: "#ebdbb2", // fg1
                outline: "#928374", // gray
                surfaceContainer: "#282828", // bg0
                surfaceContainerHigh: "#3c3836", // bg1
                surfaceContainerHighest: "#504945" // bg2
            }
        },
        light: {
            variant: "",
            strip: ["#af3a03", "#b57614", "#79740e", "#427b58", "#9d0006"],
            colors: {
                primary: "#af3a03", // faded orange
                primaryText: "#fbf1c7", // bg0
                primaryContainer: "#fcd8a1", // bright orange 22% on bg0
                secondary: "#b57614", // faded yellow
                surface: "#fbf1c7", // bg0
                surfaceText: "#3c3836", // fg1
                surfaceVariant: "#d5c4a1", // bg2
                surfaceVariantText: "#665c54", // fg3
                surfaceTint: "#af3a03", // faded orange
                background: "#fbf1c7", // bg0
                backgroundText: "#3c3836", // fg1
                outline: "#7c6f64", // bg4
                surfaceContainer: "#f2e5bc", // bg0_s
                surfaceContainerHigh: "#ebdbb2", // bg1
                surfaceContainerHighest: "#d5c4a1" // bg2
            }
        }
    },
    // https://www.nordtheme.com/docs/colors-and-palettes
    nord: {
        name: "Nord",
        dark: {
            variant: "",
            strip: ["#88c0d0", "#81a1c1", "#a3be8c", "#ebcb8b", "#bf616a"],
            colors: {
                primary: "#88c0d0", // nord8
                primaryText: "#2e3440", // nord0
                primaryContainer: "#4d627f", // nord10 50% on nord1
                secondary: "#81a1c1", // nord9
                surface: "#2e3440", // nord0
                surfaceText: "#eceff4", // nord6
                surfaceVariant: "#4c566a", // nord3
                surfaceVariantText: "#d8dee9", // nord4
                surfaceTint: "#88c0d0", // nord8
                background: "#2e3440", // nord0
                backgroundText: "#eceff4", // nord6
                outline: "#848c9d", // nord4 40% on nord3
                surfaceContainer: "#3b4252", // nord1
                surfaceContainerHigh: "#434c5e", // nord2
                surfaceContainerHighest: "#4c566a" // nord3
            }
        },
        light: {
            variant: "",
            strip: ["#5e81ac", "#88c0d0", "#a3be8c", "#d08770", "#bf616a"],
            colors: {
                primary: "#5778a0", // nord10, darkened for AA
                primaryText: "#ffffff", // white
                primaryContainer: "#c9dfe7", // nord8 35% on nord6
                secondary: "#81a1c1", // nord9
                surface: "#eceff4", // nord6
                surfaceText: "#2e3440", // nord0
                surfaceVariant: "#d8dee9", // nord4
                surfaceVariantText: "#4c566a", // nord3
                surfaceTint: "#5e81ac", // nord10
                background: "#eceff4", // nord6
                backgroundText: "#2e3440", // nord0
                outline: "#848c9d", // nord3 60% on nord4
                surfaceContainer: "#e5e9f0", // nord5
                surfaceContainerHigh: "#d8dee9", // nord4
                surfaceContainerHighest: "#c7ceda" // nord3 12% on nord4
            }
        }
    },
    // https://github.com/folke/tokyonight.nvim
    tokyonight: {
        name: "Tokyo Night",
        dark: {
            variant: "Night",
            strip: ["#7aa2f7", "#bb9af7", "#7dcfff", "#9ece6a", "#ff9e64"],
            colors: {
                primary: "#7aa2f7", // blue
                primaryText: "#16161e", // bg_dark
                primaryContainer: "#374465", // blue 30% on bg
                secondary: "#bb9af7", // magenta
                surface: "#16161e", // bg_dark
                surfaceText: "#c0caf5", // fg
                surfaceVariant: "#3b4261", // fg_gutter
                surfaceVariantText: "#a9b1d6", // fg_dark
                surfaceTint: "#7aa2f7", // blue
                background: "#16161e", // bg_dark
                backgroundText: "#c0caf5", // fg
                outline: "#737aa2", // dark5
                surfaceContainer: "#1a1b26", // bg
                surfaceContainerHigh: "#292e42", // bg_highlight
                surfaceContainerHighest: "#3b4261" // fg_gutter
            }
        },
        light: {
            variant: "Day",
            strip: ["#2e7de9", "#9854f1", "#007197", "#587539", "#b15c00"],
            colors: {
                primary: "#2b74d9", // blue, darkened for AA
                primaryText: "#ffffff", // white
                primaryContainer: "#bdcee7", // blue 20% on bg
                secondary: "#9854f1", // magenta
                surface: "#e1e2e7", // bg
                surfaceText: "#2a4b93", // fg, darkened for AA
                surfaceVariant: "#c4c8da", // bg_highlight
                surfaceVariantText: "#46527f", // fg_dark, darkened for AA
                surfaceTint: "#2e7de9", // blue
                background: "#e1e2e7", // bg
                backgroundText: "#2a4b93", // fg, darkened, darkened for AA
                outline: "#68709a", // dark5
                surfaceContainer: "#d0d5e3", // bg_dark
                surfaceContainerHigh: "#c4c8da", // bg_highlight
                surfaceContainerHighest: "#b9bed4" // fg_gutter 40% on bg_highlight
            }
        }
    },
    // https://draculatheme.com/spec
    dracula: {
        name: "Dracula",
        dark: {
            variant: "Classic",
            strip: ["#bd93f9", "#ff79c6", "#8be9fd", "#50fa7b", "#ffb86c"],
            colors: {
                primary: "#bd93f9", // purple
                primaryText: "#191a21", // background darker
                primaryContainer: "#554a71", // purple 30% on background
                secondary: "#ff79c6", // pink
                surface: "#21222c", // background dark
                surfaceText: "#f8f8f2", // foreground
                surfaceVariant: "#44475a", // current line
                surfaceVariantText: "#bcc2d3", // foreground 60% on comment
                surfaceTint: "#bd93f9", // purple
                background: "#191a21", // background darker
                backgroundText: "#f8f8f2", // foreground
                outline: "#6272a4", // comment
                surfaceContainer: "#282a36", // background
                surfaceContainerHigh: "#343746", // background light
                surfaceContainerHighest: "#424450" // background lighter
            }
        },
        light: {
            variant: "Alucard",
            strip: ["#644ac9", "#a3144d", "#036a96", "#14710a", "#a34d14"],
            colors: {
                primary: "#644AC9", // purple
                primaryText: "#FFFFFF", // white
                primaryContainer: "#e6dfe6", // purple 16% on background
                secondary: "#A3144D", // pink
                surface: "#FFFBEB", // background
                surfaceText: "#1F1F1F", // foreground
                surfaceVariant: "#CFCFDE", // selection
                surfaceVariantText: "#676148", // comment, darkened for AA
                surfaceTint: "#644AC9", // purple
                background: "#FFFBEB", // background
                backgroundText: "#1F1F1F", // foreground
                outline: "#6C664B", // comment
                surfaceContainer: "#EFEDDC", // floating
                surfaceContainerHigh: "#DEDCCF", // light
                surfaceContainerHighest: "#CECCC0" // dark
            }
        }
    },
    // https://rosepinetheme.com/palette
    rosepine: {
        name: "Rosé Pine",
        dark: {
            variant: "Main",
            strip: ["#ebbcba", "#eb6f92", "#f6c177", "#9ccfd8", "#c4a7e7"],
            colors: {
                primary: "#ebbcba", // rose
                primaryText: "#191724", // base
                primaryContainer: "#5c364c", // love 30% on surface
                secondary: "#c4a7e7", // iris
                surface: "#191724", // base
                surfaceText: "#e0def4", // text
                surfaceVariant: "#403d52", // highlight med
                surfaceVariantText: "#908caa", // subtle
                surfaceTint: "#ebbcba", // rose
                background: "#191724", // base
                backgroundText: "#e0def4", // text
                outline: "#6e6a86", // muted
                surfaceContainer: "#1f1d2e", // surface
                surfaceContainerHigh: "#26233a", // overlay
                surfaceContainerHighest: "#403d52" // highlight med
            }
        },
        light: {
            variant: "Dawn",
            strip: ["#b4637a", "#d7827e", "#ea9d34", "#286983", "#907aa9"],
            colors: {
                primary: "#ab5e74", // love, darkened for AA
                primaryText: "#ffffff", // white
                primaryContainer: "#f1d8d1", // rose 25% on base
                secondary: "#907aa9", // iris
                surface: "#faf4ed", // base
                surfaceText: "#565178", // text, darkened for AA
                surfaceVariant: "#dfdad9", // highlight med
                surfaceVariantText: "#605c74", // subtle, darkened for AA
                surfaceTint: "#d7827e", // rose
                background: "#faf4ed", // base
                backgroundText: "#565178", // text, darkened for AA
                outline: "#9893a5", // muted
                surfaceContainer: "#f2e9e1", // overlay
                surfaceContainerHigh: "#dfdad9", // highlight med
                surfaceContainerHighest: "#cecacd" // highlight high
            }
        }
    },
    // https://github.com/sainnhe/everforest/blob/master/palette.md
    everforest: {
        name: "Everforest",
        dark: {
            variant: "",
            strip: ["#a7c080", "#83c092", "#dbbc7f", "#e69875", "#e67e80"],
            colors: {
                primary: "#a7c080", // green
                primaryText: "#232a2e", // bg_dim
                primaryContainer: "#4f5c4e", // green 28% on bg0
                secondary: "#83c092", // aqua
                surface: "#232a2e", // bg_dim
                surfaceText: "#d3c6aa", // fg
                surfaceVariant: "#475258", // bg3
                surfaceVariantText: "#9faba2", // grey2, lightened for AA
                surfaceTint: "#a7c080", // green
                background: "#232a2e", // bg_dim
                backgroundText: "#d3c6aa", // fg
                outline: "#7a8478", // grey0
                surfaceContainer: "#2d353b", // bg0
                surfaceContainerHigh: "#343f44", // bg1
                surfaceContainerHighest: "#475258" // bg3
            }
        },
        light: {
            variant: "",
            strip: ["#8da101", "#35a77c", "#dfa000", "#f57d26", "#f85552"],
            colors: {
                primary: "#6e7e01", // green, darkened for AA
                primaryText: "#ffffff", // white
                primaryContainer: "#e7e5b6", // green 20% on bg0
                secondary: "#35a77c", // aqua
                surface: "#fdf6e3", // bg0
                surfaceText: "#59666e", // fg, darkened for AA
                surfaceVariant: "#e0dcc7", // bg4
                surfaceVariantText: "#626d61", // grey2, darkened for AA
                surfaceTint: "#8da101", // green
                background: "#fdf6e3", // bg0
                backgroundText: "#59666e", // fg, darkened for AA
                outline: "#829181", // grey2
                surfaceContainer: "#f4f0d9", // bg1
                surfaceContainerHigh: "#efebd4", // bg2
                surfaceContainerHighest: "#e6e2cc" // bg3
            }
        }
    },
    // https://ethanschoonover.com/solarized/
    solarized: {
        name: "Solarized",
        dark: {
            variant: "",
            strip: ["#268bd2", "#2aa198", "#859900", "#b58900", "#cb4b16"],
            colors: {
                primary: "#2f93d9", // blue, lightened for AA
                primaryText: "#002b36", // base03
                primaryContainer: "#0d4d6d", // blue 35% on base03
                secondary: "#2aa198", // cyan
                surface: "#002b36", // base03
                surfaceText: "#a0acac", // base1, lightened for AA
                surfaceVariant: "#586e75", // base01
                surfaceVariantText: "#94a3a4", // base0, lightened for AA
                surfaceTint: "#2f93d9", // blue, lightened for AA
                background: "#002b36", // base03
                backgroundText: "#a0acac", // base1, lightened for AA
                outline: "#586e75", // base01
                surfaceContainer: "#073642", // base02
                surfaceContainerHigh: "#113d48", // base01 12% on base02
                surfaceContainerHighest: "#1b444f" // base01 25% on base02
            }
        },
        light: {
            variant: "",
            strip: ["#268bd2", "#2aa198", "#859900", "#b58900", "#cb4b16"],
            colors: {
                primary: "#2076b3", // blue, darkened for AA
                primaryText: "#fdf6e3", // base3
                primaryContainer: "#d6e3e0", // blue 18% on base3
                secondary: "#2aa198", // cyan
                surface: "#fdf6e3", // base3
                surfaceText: "#4b5e64", // base01, darkened for AA
                surfaceVariant: "#d3d3c5", // base1 30% on base2
                surfaceVariantText: "#52646b", // base00, darkened for AA
                surfaceTint: "#2076b3", // blue, darkened for AA
                background: "#fdf6e3", // base3
                backgroundText: "#4b5e64", // base01, darkened for AA
                outline: "#93a1a1", // base1
                surfaceContainer: "#eee8d5", // base2
                surfaceContainerHigh: "#e0ddcd", // base1 15% on base2
                surfaceContainerHighest: "#d3d3c5" // base1 30% on base2
            }
        }
    },
    // https://github.com/joshdick/onedark.vim (dark), https://github.com/atom/one-light-syntax and https://github.com/atom/one-light-ui (light)
    onedark: {
        name: "One Dark",
        dark: {
            variant: "One Dark",
            strip: ["#61AFEF", "#C678DD", "#98C379", "#E5C07B", "#E06C75"],
            colors: {
                primary: "#61AFEF", // blue
                primaryText: "#282C34", // black
                primaryContainer: "#39536c", // blue 30% on background
                secondary: "#C678DD", // purple
                surface: "#282C34", // background
                surfaceText: "#ABB2BF", // foreground
                surfaceVariant: "#3E4452", // visual_grey
                surfaceVariantText: "#a6abb5", // mono-2, lightened for AA
                surfaceTint: "#61AFEF", // blue
                background: "#282C34", // background
                backgroundText: "#ABB2BF", // foreground
                outline: "#5C6370", // comment_grey
                surfaceContainer: "#2C323C", // cursor_grey
                surfaceContainerHigh: "#3B4048", // special_grey
                surfaceContainerHighest: "#3E4452" // visual_grey
            }
        },
        light: {
            variant: "One Light",
            strip: ["#4078F2", "#A626A4", "#50A14F", "#C18401", "#E45649"],
            colors: {
                primary: "#326ef1", // hue-2 blue, darkened for AA
                primaryText: "#FFFFFF", // white
                primaryContainer: "#d9e3f9", // blue 18% on background
                secondary: "#A626A4", // hue-3 purple
                surface: "#FAFAFA", // syntax-bg
                surfaceText: "#383A42", // mono-1
                surfaceVariant: "#DCDCDD", // ui-border
                surfaceVariantText: "#676a75", // mono-2, darkened for AA
                surfaceTint: "#326ef1", // hue-2 blue, darkened for AA
                background: "#FAFAFA", // syntax-bg
                backgroundText: "#383A42", // mono-1
                outline: "#A0A1A7", // mono-3
                surfaceContainer: "#F2F2F2", // syntax-bg darkened 3%
                surfaceContainerHigh: "#EBEBEC", // level-3, syntax-bg darkened 6%
                surfaceContainerHighest: "#DCDCDD" // ui-border
            }
        }
    },
    // https://github.com/rebelot/kanagawa.nvim/blob/master/lua/kanagawa/colors.lua
    kanagawa: {
        name: "Kanagawa",
        dark: {
            variant: "Wave",
            strip: ["#7E9CD8", "#957FB8", "#98BB6C", "#E6C384", "#E46876"],
            colors: {
                primary: "#7E9CD8", // crystalBlue
                primaryText: "#16161D", // sumiInk0
                primaryContainer: "#2D4F67", // waveBlue2
                secondary: "#957FB8", // oniViolet
                surface: "#16161D", // sumiInk0
                surfaceText: "#DCD7BA", // fujiWhite
                surfaceVariant: "#363646", // sumiInk5
                surfaceVariantText: "#C8C093", // oldWhite
                surfaceTint: "#7E9CD8", // crystalBlue
                background: "#16161D", // sumiInk0
                backgroundText: "#DCD7BA", // fujiWhite
                outline: "#727169", // fujiGray
                surfaceContainer: "#1F1F28", // sumiInk3
                surfaceContainerHigh: "#2A2A37", // sumiInk4
                surfaceContainerHighest: "#363646" // sumiInk5
            }
        },
        light: {
            variant: "Lotus",
            strip: ["#4d699b", "#624c83", "#6f894e", "#77713f", "#c84053"],
            colors: {
                primary: "#4d699b", // lotusBlue4
                primaryText: "#f2ecbc", // lotusWhite3
                primaryContainer: "#b5cbd2", // lotusBlue2
                secondary: "#624c83", // lotusViolet4
                surface: "#f2ecbc", // lotusWhite3
                surfaceText: "#545464", // lotusInk1
                surfaceVariant: "#d5cea3", // lotusWhite0
                surfaceVariantText: "#5f5c51", // lotusGray2, darkened for AA
                surfaceTint: "#4d699b", // lotusBlue4
                background: "#f2ecbc", // lotusWhite3
                backgroundText: "#545464", // lotusInk1
                outline: "#8a8980", // lotusGray3
                surfaceContainer: "#e5ddb0", // lotusWhite2
                surfaceContainerHigh: "#dcd5ac", // lotusWhite1
                surfaceContainerHighest: "#d5cea3" // lotusWhite0
            }
        }
    }
};

function theme(id) {
    return THEMES[id] || THEMES.dux;
}

// The id a saved preset has now: a retired color preset is Dux, anything else stays as stored.
function migratedPreset(id) {
    return RETIRED_PRESETS.indexOf(id) >= 0 ? "dux" : id;
}

function getPreset(id, isLight) {
    const semantic = isLight ? SEMANTIC_LIGHT : SEMANTIC_DARK;
    return Object.assign({}, semantic, theme(id)[isLight ? "light" : "dark"].colors);
}

function presetNames() {
    return THEME_ORDER.slice();
}

// Theme names are proper names and stay untranslated.
function presetLabel(id) {
    return theme(id).name;
}

// The published variant the mode uses ("Mocha", "Dawn"), or "" when the theme has none or the variant repeats its name.
function variantName(id, isLight) {
    const t = theme(id);
    const variant = t[isLight ? "light" : "dark"].variant;
    return variant === t.name ? "" : variant;
}

function strip(id, isLight) {
    return theme(id)[isLight ? "light" : "dark"].strip.slice();
}
