using System.Globalization;
using System.Text;

namespace PangeaVPN.Controls;

/// <summary>
/// Re-spells SVG path data in a form XAML's path markup reads the same way:
/// every number separated, arc flags split out of packed forms like "011",
/// and implicit repeats written as explicit commands. Coordinates are kept
/// exactly; only separators change.
/// </summary>
internal static class SvgPathData
{
    private static readonly Dictionary<char, int> Arity = new()
    {
        ['M'] = 2, ['L'] = 2, ['H'] = 1, ['V'] = 1, ['C'] = 6, ['S'] = 4,
        ['Q'] = 4, ['T'] = 2, ['A'] = 7, ['Z'] = 0,
    };

    public static string ToXaml(string d)
    {
        var sb = new StringBuilder();
        var i = 0;
        char cmd = '\0';
        while (true)
        {
            SkipSeparators(d, ref i);
            if (i >= d.Length)
            {
                break;
            }
            if (char.IsLetter(d[i]))
            {
                cmd = d[i++];
                if (char.ToUpperInvariant(cmd) == 'Z')
                {
                    sb.Append(cmd).Append(' ');
                    continue;
                }
            }
            else if (cmd == '\0')
            {
                throw new FormatException($"path data starts with a number: {d}");
            }
            var upper = char.ToUpperInvariant(cmd);
            var arity = Arity[upper];
            sb.Append(cmd);
            for (var n = 0; n < arity; n++)
            {
                SkipSeparators(d, ref i);
                // Arc flags (the 4th and 5th arguments) are one digit each and
                // may be written with no separator.
                var value = upper == 'A' && n is 3 or 4 ? ReadFlag(d, ref i) : ReadNumber(d, ref i);
                sb.Append(' ').Append(value);
            }
            sb.Append(' ');
            // A moveto's implicit repeats are linetos.
            if (upper == 'M')
            {
                cmd = cmd == 'M' ? 'L' : 'l';
            }
        }
        return sb.ToString().TrimEnd();
    }

    private static void SkipSeparators(string d, ref int i)
    {
        while (i < d.Length && (char.IsWhiteSpace(d[i]) || d[i] == ','))
        {
            i++;
        }
    }

    private static string ReadFlag(string d, ref int i)
    {
        if (i < d.Length && d[i] is '0' or '1')
        {
            return d[i++].ToString();
        }
        throw new FormatException($"bad arc flag at {i}: {d}");
    }

    private static string ReadNumber(string d, ref int i)
    {
        var start = i;
        if (i < d.Length && d[i] is '+' or '-')
        {
            i++;
        }
        var seenDot = false;
        var seenDigit = false;
        while (i < d.Length)
        {
            var c = d[i];
            if (char.IsAsciiDigit(c))
            {
                seenDigit = true;
                i++;
            }
            else if (c == '.' && !seenDot)
            {
                seenDot = true;
                i++;
            }
            else
            {
                break;
            }
        }
        if (i < d.Length && d[i] is 'e' or 'E' && seenDigit)
        {
            var save = i;
            i++;
            if (i < d.Length && d[i] is '+' or '-')
            {
                i++;
            }
            if (i < d.Length && char.IsAsciiDigit(d[i]))
            {
                while (i < d.Length && char.IsAsciiDigit(d[i]))
                {
                    i++;
                }
            }
            else
            {
                i = save;
            }
        }
        if (!seenDigit)
        {
            throw new FormatException($"expected a number at {start}: {d}");
        }
        var text = d[start..i];
        // Normalise ".5" and "-.5" so no parser has to guess.
        return double.Parse(text, NumberStyles.Float, CultureInfo.InvariantCulture).ToString("R", CultureInfo.InvariantCulture);
    }
}
