part of '../main.dart';

class PaymentIcons {
  const PaymentIcons._();

  static const mpesa = 'assets/payment_icons/mpesa.svg';
  static const airtel = 'assets/payment_icons/airtel.svg';
  static const bank = 'assets/payment_icons/bank.svg';
  static const visa = 'assets/payment_icons/visa.svg';
  static const mastercard = 'assets/payment_icons/mastercard.svg';
  static const paypal = 'assets/payment_icons/paypal.svg';
}

class PaymentMethodMark extends StatelessWidget {
  const PaymentMethodMark({
    super.key,
    required this.asset,
    this.size = 22,
    this.semanticsLabel,
  });

  final String asset;
  final double size;
  final String? semanticsLabel;

  @override
  Widget build(BuildContext context) {
    return SizedBox.square(
      dimension: size,
      child: SvgPicture.asset(
        asset,
        fit: BoxFit.contain,
        semanticsLabel: semanticsLabel,
      ),
    );
  }
}

class PaymentMethodLabel extends StatelessWidget {
  const PaymentMethodLabel({
    super.key,
    required this.asset,
    required this.label,
    this.iconSize = 20,
  });

  final String asset;
  final String label;
  final double iconSize;

  @override
  Widget build(BuildContext context) {
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        PaymentMethodMark(asset: asset, size: iconSize, semanticsLabel: label),
        const SizedBox(width: 10),
        Text(label),
      ],
    );
  }
}

class PaymentMethodHeader extends StatelessWidget {
  const PaymentMethodHeader({
    super.key,
    required this.title,
    required this.assets,
  });

  final String title;
  final List<String> assets;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        for (final asset in assets) ...[
          PaymentMethodMark(asset: asset, size: 28, semanticsLabel: title),
          const SizedBox(width: 8),
        ],
        Expanded(
          child: Text(
            title,
            style: const TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
          ),
        ),
      ],
    );
  }
}

class ProfileRow extends StatelessWidget {
  const ProfileRow({
    super.key,
    required this.icon,
    required this.title,
    required this.value,
    required this.color,
  });

  final IconData icon;
  final String title;
  final String value;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        CircleAvatar(
          radius: 18,
          backgroundColor: color.withValues(alpha: 0.10),
          child: Icon(icon, color: color, size: 19),
        ),
        const SizedBox(width: 12),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(title, style: const TextStyle(fontWeight: FontWeight.w800)),
              const SizedBox(height: 2),
              Text(value, style: const TextStyle(color: NyleColors.slate)),
            ],
          ),
        ),
      ],
    );
  }
}

class VerifyCard extends StatelessWidget {
  const VerifyCard({
    super.key,
    required this.title,
    required this.subtitle,
    required this.controller,
    required this.verified,
    required this.icon,
    this.onVerify,
  });

  final String title;
  final String subtitle;
  final TextEditingController controller;
  final bool verified;
  final IconData icon;
  final VoidCallback? onVerify;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(icon, color: NyleColors.blue),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      title,
                      style: const TextStyle(fontWeight: FontWeight.w800),
                    ),
                    Text(
                      subtitle,
                      style: const TextStyle(
                        color: NyleColors.slate,
                        fontSize: 12,
                      ),
                    ),
                  ],
                ),
              ),
              if (verified)
                const StatusPill(
                  label: 'Done',
                  icon: Icons.check,
                  color: NyleColors.teal,
                ),
            ],
          ),
          if (!verified) ...[
            const SizedBox(height: 14),
            NyleTextField(
              controller: controller,
              label: '6 digit code',
              icon: Icons.numbers,
              maxLength: 6,
              keyboardType: TextInputType.number,
            ),
            if (onVerify != null) ...[
              const SizedBox(height: 10),
              SizedBox(
                width: double.infinity,
                child: OutlinedButton(
                  onPressed: onVerify,
                  child: const Text('Verify'),
                ),
              ),
            ],
          ],
        ],
      ),
    );
  }
}

class NyleTextField extends StatelessWidget {
  const NyleTextField({
    super.key,
    this.controller,
    required this.label,
    required this.icon,
    this.keyboardType,
    this.obscureText = false,
    this.maxLength,
    this.inputFormatters,
  });

  final TextEditingController? controller;
  final String label;
  final IconData icon;
  final TextInputType? keyboardType;
  final bool obscureText;
  final int? maxLength;
  final List<TextInputFormatter>? inputFormatters;

  @override
  Widget build(BuildContext context) {
    return TextField(
      controller: controller,
      keyboardType: keyboardType,
      obscureText: obscureText,
      maxLength: maxLength,
      inputFormatters: inputFormatters,
      decoration: InputDecoration(
        counterText: '',
        hintText: label,
        prefixIcon: Icon(icon),
        filled: true,
        fillColor: NyleColors.field,
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.border),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.border),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.blue, width: 1.5),
        ),
      ),
    );
  }
}

class NyleCard extends StatelessWidget {
  const NyleCard({super.key, required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(16),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: NyleColors.border),
        boxShadow: const [
          BoxShadow(
            color: Color(0x0A0F172A),
            blurRadius: 16,
            offset: Offset(0, 8),
          ),
        ],
      ),
      child: child,
    );
  }
}

class BrandLockup extends StatelessWidget {
  const BrandLockup({super.key, this.compact = false, this.centered = false});

  final bool compact;
  final bool centered;

  @override
  Widget build(BuildContext context) {
    final content = Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Container(
          width: compact ? 34 : 44,
          height: compact ? 34 : 44,
          decoration: BoxDecoration(
            color: NyleColors.blue,
            borderRadius: BorderRadius.circular(10),
          ),
          child: Icon(
            Icons.route_outlined,
            color: Colors.white,
            size: compact ? 19 : 24,
          ),
        ),
        const SizedBox(width: 10),
        Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              'NylePay',
              style: TextStyle(
                fontSize: compact ? 17 : 22,
                fontWeight: FontWeight.w900,
                color: NyleColors.ink,
                height: 1,
              ),
            ),
            if (!compact)
              const Text(
                'One account. Many ways to move money.',
                style: TextStyle(
                  color: NyleColors.slate,
                  fontSize: 12,
                  fontWeight: FontWeight.w700,
                ),
              ),
          ],
        ),
      ],
    );

    if (centered) {
      return Center(child: content);
    }
    return content;
  }
}

class StepDots extends StatelessWidget {
  const StepDots({super.key, required this.current, required this.total});

  final int current;
  final int total;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: List.generate(
        total,
        (index) => Expanded(
          child: AnimatedContainer(
            duration: const Duration(milliseconds: 180),
            height: 5,
            margin: EdgeInsets.only(right: index == total - 1 ? 0 : 8),
            decoration: BoxDecoration(
              color: index <= current ? NyleColors.blue : NyleColors.border,
              borderRadius: BorderRadius.circular(99),
            ),
          ),
        ),
      ),
    );
  }
}

class PinDots extends StatelessWidget {
  const PinDots({super.key, required this.length});

  final int length;

  @override
  Widget build(BuildContext context) {
    return Row(
      mainAxisAlignment: MainAxisAlignment.center,
      children: List.generate(
        4,
        (index) => AnimatedContainer(
          duration: const Duration(milliseconds: 160),
          width: 16,
          height: 16,
          margin: const EdgeInsets.symmetric(horizontal: 7),
          decoration: BoxDecoration(
            color: index < length ? NyleColors.blue : Colors.transparent,
            border: Border.all(
              color: index < length ? NyleColors.blue : NyleColors.border,
              width: 1.5,
            ),
            shape: BoxShape.circle,
          ),
        ),
      ),
    );
  }
}

class NumberPad extends StatelessWidget {
  const NumberPad({
    super.key,
    required this.onTap,
    required this.onDelete,
    this.onBiometric,
  });

  final ValueChanged<String> onTap;
  final VoidCallback onDelete;
  final VoidCallback? onBiometric;

  @override
  Widget build(BuildContext context) {
    final keys = ['1', '2', '3', '4', '5', '6', '7', '8', '9'];
    return SizedBox(
      width: 300,
      child: Column(
        children: [
          for (var row = 0; row < 3; row++)
            Row(
              children: [
                for (var col = 0; col < 3; col++)
                  Expanded(
                    child: PadButton(
                      label: keys[row * 3 + col],
                      onTap: () => onTap(keys[row * 3 + col]),
                    ),
                  ),
              ],
            ),
          Row(
            children: [
              Expanded(
                child: PadButton(icon: Icons.fingerprint, onTap: onBiometric),
              ),
              Expanded(
                child: PadButton(label: '0', onTap: () => onTap('0')),
              ),
              Expanded(
                child: PadButton(
                  icon: Icons.backspace_outlined,
                  onTap: onDelete,
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class PadButton extends StatelessWidget {
  const PadButton({super.key, this.label, this.icon, this.onTap});

  final String? label;
  final IconData? icon;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.all(6),
      child: InkWell(
        borderRadius: BorderRadius.circular(44),
        onTap: onTap,
        child: Container(
          height: 64,
          decoration: BoxDecoration(
            color: onTap == null ? Colors.transparent : Colors.white,
            shape: BoxShape.circle,
            border: Border.all(
              color: onTap == null ? Colors.transparent : NyleColors.border,
            ),
          ),
          child: Center(
            child: icon != null
                ? Icon(
                    icon,
                    color: onTap == null ? NyleColors.border : NyleColors.ink,
                  )
                : Text(
                    label ?? '',
                    style: const TextStyle(
                      fontSize: 22,
                      fontWeight: FontWeight.w800,
                    ),
                  ),
          ),
        ),
      ),
    );
  }
}

class StatusPill extends StatelessWidget {
  const StatusPill({
    super.key,
    required this.label,
    required this.icon,
    required this.color,
    this.foreground,
  });

  final String label;
  final IconData icon;
  final Color color;
  final Color? foreground;

  @override
  Widget build(BuildContext context) {
    final textColor = foreground ?? color;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 5),
      decoration: BoxDecoration(
        color: color.withValues(alpha: foreground == null ? 0.11 : 0.24),
        borderRadius: BorderRadius.circular(99),
        border: Border.all(color: color.withValues(alpha: 0.18)),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(icon, color: textColor, size: 13),
          const SizedBox(width: 4),
          Text(
            label,
            style: TextStyle(
              color: textColor,
              fontSize: 11,
              fontWeight: FontWeight.w800,
            ),
          ),
        ],
      ),
    );
  }
}

class SectionTitle extends StatelessWidget {
  const SectionTitle({super.key, required this.title, required this.action});

  final String title;
  final String action;

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        Text(
          title,
          style: const TextStyle(fontSize: 18, fontWeight: FontWeight.w900),
        ),
        const Spacer(),
        Text(
          action,
          style: const TextStyle(
            color: NyleColors.blue,
            fontWeight: FontWeight.w800,
            fontSize: 12,
          ),
        ),
      ],
    );
  }
}

void _openMiniApp(
  BuildContext context,
  String title, {
  required LocalPinVerifier pinVerifier,
  required bool biometricsEnabled,
  UserProfile? profile,
}) {
  Navigator.of(context).push(
    MaterialPageRoute<void>(
      builder: (_) => MiniAppScreen(
        title: title,
        pinVerifier: pinVerifier,
        biometricsEnabled: biometricsEnabled,
        profile: profile,
      ),
    ),
  );
}
