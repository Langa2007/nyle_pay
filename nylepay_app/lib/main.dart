import 'dart:convert';
import 'dart:async';
import 'dart:math';

import 'package:crypto/crypto.dart';
import 'package:device_preview/device_preview.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:flutter_svg/flutter_svg.dart';
import 'package:http/http.dart' as http;
import 'package:shared_preferences/shared_preferences.dart';

part 'app/nylepay_app.dart';
part 'screens/onboarding_flow.dart';
part 'screens/passcode_screen.dart';
part 'screens/home_screen.dart';
part 'screens/profile_screen.dart';
part 'screens/mini_app_screen.dart';
part 'widgets/app_sidebar.dart';
part 'widgets/common_widgets.dart';
part 'services/nyle_api_client.dart';
part 'services/session_store.dart';
part 'models/app_models.dart';
part 'data/sample_data.dart';
part 'theme/nyle_colors.dart';

void main() {
  runApp(
    DevicePreview(
      enabled: !kReleaseMode,
      builder: (context) => const NylePayApp(),
    ),
  );
}
